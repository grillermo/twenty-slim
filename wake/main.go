// twenty-wake answers daisolar-crm.grillermo.com in front of Twenty's Node server and starts that
// server only when a request comes in. Requests that arrive while it is asleep wait in a queue
// and go through as soon as it answers. After a stretch with no use (45 minutes by default) it
// stops Node again, to give its RAM back; the next request starts it anew.
//
//	twenty-wake -listen 127.0.0.1:3072 -backend http://127.0.0.1:3071 -idle 45m -- node dist/main
//
// Twenty takes its port from packages/twenty-server/.env (which overrides the environment), so
// -backend must match NODE_PORT there.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:3072", "address to answer on")
	backendFlag := flag.String("backend", "http://127.0.0.1:3071", "where Twenty's server listens (NODE_PORT in its .env)")
	health := flag.String("health", "/healthz", "path that answers below 500 once the server is up")
	idle := flag.Duration("idle", 45*time.Minute, "stop the server after this long without use")
	readyTimeout := flag.Duration("ready-timeout", 3*time.Minute, "give up on a start that takes longer than this")
	dir := flag.String("dir", ".", "directory to run the command in")
	flag.Parse()
	command := flag.Args()
	if len(command) == 0 {
		fmt.Fprintln(os.Stderr, "usage: twenty-wake [flags] -- <command to start the server>")
		os.Exit(2)
	}
	log.SetFlags(log.LstdFlags)

	backend, err := url.Parse(*backendFlag)
	if err != nil || backend.Host == "" {
		log.Fatalf("bad -backend %q", *backendFlag)
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		log.Fatal(err)
	}
	healthURL := backend.JoinPath(*health).String()
	sup := newSupervisor(command, absDir, os.Environ(), healthURL, *readyTimeout, newRingLog(40))
	h := newHandler(sup, backend, *idle)
	go h.watchIdle(30 * time.Second)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		sig := <-signals
		log.Printf("%s: stopping the server and exiting", sig)
		sup.shutdown()
		os.Exit(0)
	}()

	log.Printf("answering on http://%s, Twenty on %s when woken, asleep after %s without use", *listen, backend, *idle)
	log.Fatal(http.ListenAndServe(*listen, h))
}
