package main

import (
	"strings"
	"sync"
)

// ringLog keeps the last lines the server printed, to show in /__wake/status when it fails.
type ringLog struct {
	mu      sync.Mutex
	max     int
	lines   []string
	partial string
}

func newRingLog(max int) *ringLog { return &ringLog{max: max} }

func (r *ringLog) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	parts := strings.Split(r.partial+string(p), "\n")
	r.partial = parts[len(parts)-1]
	for _, line := range parts[:len(parts)-1] {
		r.lines = append(r.lines, line)
	}
	if over := len(r.lines) - r.max; over > 0 {
		r.lines = append([]string(nil), r.lines[over:]...)
	}
	return len(p), nil
}

func (r *ringLog) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := strings.Join(r.lines, "\n")
	if r.partial != "" {
		out += "\n" + r.partial
	}
	return strings.TrimLeft(out, "\n")
}

func (r *ringLog) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines, r.partial = nil, ""
}
