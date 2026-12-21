package lib

import (
	"strings"
	"sync"
)

// DryRun collects the cloud endpoints a command would call, without calling them.
type DryRun struct {
	mu        sync.Mutex
	endpoints []string
}

func (d *DryRun) record(url string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.endpoints = append(d.endpoints, strings.TrimPrefix(url, CloudBaseURL))
}

// Endpoints returns the recorded request paths in call order.
func (d *DryRun) Endpoints() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.endpoints...)
}

// Count returns how many calls were recorded.
func (d *DryRun) Count() int { return len(d.Endpoints()) }
