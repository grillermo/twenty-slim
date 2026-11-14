package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// When re-run as the fake Twenty server, the test binary serves on BACKEND_PORT after a short
// boot delay, and echoes what it got.
func TestMain(m *testing.M) {
	switch os.Getenv("WAKE_TEST_ROLE") {
	case "server":
		time.Sleep(300 * time.Millisecond)
		http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "twenty %s %s %s host=%s xff=%s", r.Method, r.URL.RequestURI(), b, r.Host, r.Header.Get("X-Forwarded-For"))
		})
		fmt.Println("fake twenty listening")
		http.ListenAndServe("127.0.0.1:"+os.Getenv("BACKEND_PORT"), nil)
		return
	case "crash":
		fmt.Println("boom: database unreachable")
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func setup(t *testing.T, role string, idle time.Duration) (*handler, *httptest.Server) {
	t.Helper()
	port := freePort(t)
	backend := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)}
	env := append(os.Environ(), "WAKE_TEST_ROLE="+role, fmt.Sprintf("BACKEND_PORT=%d", port))
	sup := newSupervisor([]string{os.Args[0]}, t.TempDir(), env, backend.JoinPath("/healthz").String(), 10*time.Second, newRingLog(40))
	h := newHandler(sup, backend, idle)
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); sup.shutdown() })
	return h, srv
}

func do(t *testing.T, method, u, accept, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func waitState(t *testing.T, h *handler, want state) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if h.sup.status().State == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("state %s, want %s", h.sup.status().State, want)
}

func TestStartsAsleep(t *testing.T) {
	h, srv := setup(t, "server", time.Hour)
	code, body := do(t, "GET", srv.URL+"/__wake/status", "", "")
	if code != 200 || !strings.Contains(body, `"state":"stopped"`) {
		t.Fatalf("got %d %s", code, body)
	}
	if s := h.sup.status().State; s != stateStopped {
		t.Fatalf("state %s, want stopped", s)
	}
}

func TestPageLoadWakesAndIsHeldUntilUp(t *testing.T) {
	_, srv := setup(t, "server", time.Hour)
	code, body := do(t, "GET", srv.URL+"/objects/people?view=1", "text/html", "")
	if code != 200 || !strings.HasPrefix(body, "twenty GET /objects/people?view=1") {
		t.Fatalf("got %d %q", code, body)
	}
}

func TestQueuedRequestsAllGoThroughWithTheirBodies(t *testing.T) {
	h, srv := setup(t, "server", time.Hour)
	const n = 8
	var wg sync.WaitGroup
	results := make([]string, n)
	for i := range n {
		wg.Go(func() {
			code, body := do(t, "POST", srv.URL+"/rest/people", "application/json", fmt.Sprintf(`{"n":%d}`, i))
			results[i] = fmt.Sprintf("%d %s", code, body)
		})
	}
	wg.Wait()
	for i, got := range results {
		if !strings.HasPrefix(got, fmt.Sprintf(`200 twenty POST /rest/people {"n":%d}`, i)) {
			t.Fatalf("request %d: %q", i, got)
		}
	}
	if s := h.sup.status().State; s != stateRunning {
		t.Fatalf("state %s, want running", s)
	}
}

func TestForwardedHeadersPassThrough(t *testing.T) {
	_, srv := setup(t, "server", time.Hour)
	req, _ := http.NewRequest("GET", srv.URL+"/graphql", nil)
	req.Host = "daisolar-crm.grillermo.com"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(b), "host=daisolar-crm.grillermo.com xff=203.0.113.9") {
		t.Fatalf("got %q", b)
	}
}

func TestEventStreamDoesNotWake(t *testing.T) {
	h, srv := setup(t, "server", time.Hour)
	code, _ := do(t, "POST", srv.URL+"/metadata", "text/event-stream", `{"query":"subscription"}`)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", code)
	}
	time.Sleep(200 * time.Millisecond)
	if s := h.sup.status().State; s != stateStopped {
		t.Fatalf("state %s, want stopped", s)
	}
}

func TestEventStreamDoesNotCountAsUse(t *testing.T) {
	h, srv := setup(t, "server", 300*time.Millisecond)
	h.sup.start()
	waitState(t, h, stateRunning)
	time.Sleep(350 * time.Millisecond)
	if code, _ := do(t, "POST", srv.URL+"/metadata", "text/event-stream", "{}"); code != 200 {
		t.Fatalf("stream got %d while running", code)
	}
	if !h.sleepIfIdle(time.Now()) {
		t.Fatal("the event stream counted as use")
	}
	waitState(t, h, stateStopped)
}

func TestIdleStopsAndNextRequestWakesAgain(t *testing.T) {
	h, srv := setup(t, "server", 200*time.Millisecond)
	if code, _ := do(t, "GET", srv.URL+"/", "", ""); code != 200 {
		t.Fatal("first request failed")
	}
	if h.sleepIfIdle(time.Now()) {
		t.Fatal("stopped right after use")
	}
	time.Sleep(250 * time.Millisecond)
	if !h.sleepIfIdle(time.Now()) {
		t.Fatal("not stopped after the idle timeout")
	}
	waitState(t, h, stateStopped)
	code, body := do(t, "GET", srv.URL+"/again", "", "")
	if code != 200 || !strings.HasPrefix(body, "twenty GET /again") {
		t.Fatalf("got %d %q", code, body)
	}
}

func TestRequestInFlightKeepsItUp(t *testing.T) {
	h, _ := setup(t, "server", time.Millisecond)
	h.sup.start()
	waitState(t, h, stateRunning)
	h.begin()
	time.Sleep(5 * time.Millisecond)
	if h.sleepIfIdle(time.Now()) {
		t.Fatal("stopped with a request in flight")
	}
	h.end()
}

func TestRequestDuringStopWaitsForNextStart(t *testing.T) {
	h, srv := setup(t, "server", time.Hour)
	h.sup.start()
	waitState(t, h, stateRunning)
	cmd, exited, ok := h.sup.markStopping()
	if !ok {
		t.Fatal("could not mark stopping")
	}
	done := make(chan string)
	go func() {
		code, body := do(t, "GET", srv.URL+"/during-stop", "", "")
		done <- fmt.Sprintf("%d %s", code, body)
	}()
	time.Sleep(100 * time.Millisecond)
	h.sup.kill(cmd, exited)
	if got := <-done; !strings.HasPrefix(got, "200 twenty GET /during-stop") {
		t.Fatalf("got %q", got)
	}
}

func TestCrashOnStartIsReportedWithLog(t *testing.T) {
	h, srv := setup(t, "crash", time.Hour)
	code, body := do(t, "GET", srv.URL+"/", "", "")
	if code != http.StatusServiceUnavailable || !strings.Contains(body, "did not start") {
		t.Fatalf("got %d %q", code, body)
	}
	_, body = do(t, "GET", srv.URL+"/__wake/status", "", "")
	var st map[string]any
	json.Unmarshal([]byte(body), &st)
	if !strings.Contains(fmt.Sprint(st["log"]), "boom: database unreachable") || st["error"] == nil {
		t.Fatalf("status %s", body)
	}
	// The next request tries again rather than staying failed forever.
	h.sup.start()
	waitState(t, h, stateFailed)
}
