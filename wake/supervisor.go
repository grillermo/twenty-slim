package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type state string

const (
	stateStopped  state = "stopped"
	stateStarting state = "starting"
	stateRunning  state = "running"
	stateStopping state = "stopping"
	stateFailed   state = "failed"
)

// supervisor starts Twenty's Node server on demand and stops it again. One process at a time.
type supervisor struct {
	command      []string
	dir          string
	env          []string
	healthURL    string // answers below 500 once the server is up (/healthz)
	readyTimeout time.Duration
	stopTimeout  time.Duration
	logs         *ringLog

	mu        sync.Mutex
	state     state
	proc      *exec.Cmd
	ready     chan struct{} // closed when the process leaves "starting"
	exited    chan struct{} // closed when the process has exited and state is updated
	err       string        // why the last start failed
	startedAt time.Time
}

func newSupervisor(command []string, dir string, env []string, healthURL string, readyTimeout time.Duration, logs *ringLog) *supervisor {
	return &supervisor{
		command: command, dir: dir, env: env, healthURL: healthURL, logs: logs,
		readyTimeout: readyTimeout, stopTimeout: 30 * time.Second,
		state: stateStopped,
	}
}

var closedChan = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

type status struct {
	State     state  `json:"state"`
	Error     string `json:"error,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
}

func (s *supervisor) status() status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := status{State: s.state, Error: s.err}
	if !s.startedAt.IsZero() && s.state != stateStopped {
		st.StartedAt = s.startedAt.Format(time.RFC3339)
	}
	return st
}

func (s *supervisor) running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == stateRunning
}

// start launches the server unless it is already starting or running. The returned channel is
// closed once it is up or has failed; check running() afterwards.
func (s *supervisor) start() <-chan struct{} {
	for {
		s.mu.Lock()
		switch s.state {
		case stateRunning:
			s.mu.Unlock()
			return closedChan
		case stateStarting:
			ch := s.ready
			s.mu.Unlock()
			return ch
		case stateStopping:
			ex := s.exited
			s.mu.Unlock()
			<-ex
			continue
		}
		s.spawnLocked()
		ch := s.ready
		s.mu.Unlock()
		return ch
	}
}

func (s *supervisor) spawnLocked() {
	cmd := exec.Command(s.command[0], s.command[1:]...)
	cmd.Dir = s.dir
	cmd.Env = s.env
	cmd.Stdout = io.MultiWriter(os.Stdout, s.logs)
	cmd.Stderr = io.MultiWriter(os.Stderr, s.logs)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // so stop() reaches node behind env

	s.ready = make(chan struct{})
	s.exited = make(chan struct{})
	s.err = ""
	s.startedAt = time.Now()
	s.logs.reset()
	log.Printf("starting %v", s.command)
	if err := cmd.Start(); err != nil {
		s.state = stateFailed
		s.err = err.Error()
		close(s.ready)
		close(s.exited)
		return
	}
	s.state = stateStarting
	s.proc = cmd
	go s.wait(cmd, s.ready, s.exited)
	go s.probe(cmd, s.ready, s.exited)
}

func (s *supervisor) wait(cmd *exec.Cmd, ready, exited chan struct{}) {
	err := cmd.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.state {
	case stateStarting:
		s.state = stateFailed
		if s.err == "" {
			s.err = fmt.Sprintf("the server exited while starting (%v)", err)
		}
		close(ready)
	case stateRunning:
		log.Printf("server exited on its own (%v)", err)
		s.state = stateStopped
	default:
		if s.state != stateFailed {
			s.state = stateStopped
		}
	}
	s.proc = nil
	close(exited)
}

// probe polls the health URL until the server answers, it exits, or readyTimeout passes.
func (s *supervisor) probe(cmd *exec.Cmd, ready, exited chan struct{}) {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(s.readyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return
		case <-time.After(250 * time.Millisecond):
		}
		res, err := client.Get(s.healthURL)
		if err != nil {
			continue
		}
		res.Body.Close()
		if res.StatusCode >= 500 {
			continue
		}
		s.mu.Lock()
		if s.state == stateStarting && s.proc == cmd {
			s.state = stateRunning
			log.Printf("server up after %s", time.Since(s.startedAt).Round(100*time.Millisecond))
			close(ready)
		}
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	if s.state == stateStarting && s.proc == cmd {
		s.err = fmt.Sprintf("the server did not answer within %s", s.readyTimeout)
	}
	s.mu.Unlock()
	s.kill(cmd, exited) // wait() then marks it failed with that error
}

// markStopping flags a running server as stopping and hands back what kill() needs; anything
// but a running server is left alone (ok false).
func (s *supervisor) markStopping() (cmd *exec.Cmd, exited chan struct{}, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != stateRunning {
		return nil, nil, false
	}
	s.state = stateStopping
	return s.proc, s.exited, true
}

// stop shuts a running server down; anything else is left alone.
func (s *supervisor) stop() {
	if cmd, exited, ok := s.markStopping(); ok {
		s.kill(cmd, exited)
	}
}

// shutdown stops whatever process there is, in any state. For the wrapper's own exit.
func (s *supervisor) shutdown() {
	s.mu.Lock()
	cmd, exited := s.proc, s.exited
	if s.state == stateStarting {
		close(s.ready) // waiters see it is not running
	}
	if cmd != nil && s.state != stateStopping {
		s.state = stateStopping
	}
	s.mu.Unlock()
	if cmd != nil {
		s.kill(cmd, exited)
	}
}

// kill sends SIGTERM to the process group, then SIGKILL after stopTimeout, and waits for exit.
func (s *supervisor) kill(cmd *exec.Cmd, exited chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pgid := cmd.Process.Pid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(s.stopTimeout):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-exited
	}
}
