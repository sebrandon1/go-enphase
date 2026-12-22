package lib

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

const telemetryBody = `{"system_id":1,"devices":{"meters":[{"id":7,"name":"Production","channels":[{"channel_id":1,"power":1500.5,"last_report_at":1700000000}]}]}}`

func cloudServer(t *testing.T, hits *atomic.Int32) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/api/v4/systems/1/latest_telemetry" {
			_, _ = w.Write([]byte(telemetryBody))
			return
		}
		_, _ = w.Write([]byte(`{"systems":[]}`))
	}))
	orig := CloudBaseURL
	CloudBaseURL = srv.URL
	t.Cleanup(func() { CloudBaseURL = orig; srv.Close() })
}

func TestLatestTelemetryCacheHitAndMiss(t *testing.T) {
	var hits atomic.Int32
	cloudServer(t, &hits)
	dir := filepath.Join(t.TempDir(), "cache")
	c, _ := NewClientWithOptions("k", "t", WithCache(dir, time.Minute))

	for i := 0; i < 3; i++ {
		got, err := c.GetLatestTelemetry("1")
		if err != nil || got.Devices["meters"][0].Channels[0].Power != 1500.5 {
			t.Fatalf("call %d: %v %+v", i, err, got)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("server hits = %d, want 1 (2 cache hits)", hits.Load())
	}

	// A fresh client over the same dir still hits the cache (persists across runs).
	c2, _ := NewClientWithOptions("k", "t", WithCache(dir, time.Minute))
	if _, err := c2.GetLatestTelemetry("1"); err != nil || hits.Load() != 1 {
		t.Errorf("fresh client: err=%v hits=%d", err, hits.Load())
	}
}

func TestCacheExpiresAfterTTL(t *testing.T) {
	var hits atomic.Int32
	cloudServer(t, &hits)
	c, _ := NewClientWithOptions("k", "t", WithCache(t.TempDir(), time.Minute))
	now := time.Now()
	c.cache.now = func() time.Time { return now }

	_, _ = c.GetLatestTelemetry("1")
	now = now.Add(2 * time.Minute)
	_, _ = c.GetLatestTelemetry("1")
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2 after expiry", hits.Load())
	}
}

func TestCacheOnlyAppliesToLatestTelemetry(t *testing.T) {
	var hits atomic.Int32
	cloudServer(t, &hits)
	c, _ := NewClientWithOptions("k", "t", WithCache(t.TempDir(), time.Minute))
	_, _ = c.ListSystems()
	_, _ = c.ListSystems()
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2 (systems list is not cached)", hits.Load())
	}
}

func TestCacheKeyIncludesParams(t *testing.T) {
	if cacheKeyFor("u", map[string]string{"a": "1"}) == cacheKeyFor("u", map[string]string{"a": "2"}) {
		t.Error("different params must give different keys")
	}
	if cacheKeyFor("u", map[string]string{"a": "1", "b": "2"}) != cacheKeyFor("u", map[string]string{"b": "2", "a": "1"}) {
		t.Error("key must not depend on map order")
	}
}

func TestErrorsAreNotCached(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	orig := CloudBaseURL
	CloudBaseURL = srv.URL
	defer func() { CloudBaseURL = orig }()
	c, _ := NewClientWithOptions("k", "t", WithCache(t.TempDir(), time.Minute))
	_, _ = c.GetLatestTelemetry("1")
	_, _ = c.GetLatestTelemetry("1")
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2", hits.Load())
	}
}

func TestQuotaCountsOnlyRealRequests(t *testing.T) {
	var hits atomic.Int32
	cloudServer(t, &hits)
	q := NewQuotaTracker(filepath.Join(t.TempDir(), "q.json"), 100)
	q.Warn = nil
	c, _ := NewClientWithOptions("k", "t", WithCache(t.TempDir(), time.Minute), WithQuotaTracker(q))
	for i := 0; i < 3; i++ {
		_, _ = c.GetLatestTelemetry("1")
	}
	if q.UsedThisMonth() != 1 {
		t.Errorf("quota used = %d, want 1 (cache hits are free)", q.UsedThisMonth())
	}
}

func TestQuotaExhaustionBlocksRequests(t *testing.T) {
	var hits atomic.Int32
	cloudServer(t, &hits)
	q := NewQuotaTracker(filepath.Join(t.TempDir(), "q.json"), 1)
	q.Warn = nil
	c, _ := NewClientWithOptions("k", "t", WithQuotaTracker(q))
	if _, err := c.ListSystems(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListSystems(); err == nil {
		t.Fatal("second call should be refused")
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want 1", hits.Load())
	}
}

func TestDryRunMakesNoRequests(t *testing.T) {
	var hits atomic.Int32
	cloudServer(t, &hits)
	d := &DryRun{}
	c, _ := NewClientWithOptions("k", "t", WithDryRun(d))
	if _, err := c.ListSystems(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetLatestTelemetry("1"); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Errorf("dry run sent %d requests", hits.Load())
	}
	want := []string{"/api/v4/systems", "/api/v4/systems/1/latest_telemetry"}
	got := d.Endpoints()
	if d.Count() != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("endpoints = %v, want %v", got, want)
	}
}
