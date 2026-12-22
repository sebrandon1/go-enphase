package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

func envoyCollector(t *testing.T, fw mockenvoy.Firmware) *Collector {
	t.Helper()
	srv := mockenvoy.NewServer(mockenvoy.WithFirmware(fw))
	t.Cleanup(srv.Close)
	return &Collector{cfg: &Config{}, envoy: &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}}
}

func TestCollectBatteryAndGridWithBattery(t *testing.T) {
	soc, grid := envoyCollector(t, mockenvoy.Metered).collectBatteryAndGrid(context.Background())
	if soc == nil || *soc != 60 || grid == nil || *grid != 1 {
		t.Errorf("soc=%v grid=%v, want 60 and 1 (grid-tied)", soc, grid)
	}
}

func TestCollectBatteryAndGridWithoutBatteryIsQuiet(t *testing.T) {
	// A gateway without batteries 404s these endpoints: no values, no failure.
	for _, fw := range []mockenvoy.Firmware{mockenvoy.NonMetered, mockenvoy.NoMeters} {
		soc, grid := envoyCollector(t, fw).collectBatteryAndGrid(context.Background())
		if soc != nil || grid != nil {
			t.Errorf("%s: soc=%v grid=%v, want nil", fw, soc, grid)
		}
	}
}

func TestCollectBatteryAndGridFallsBackToLiveData(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ivp/livedata/status" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"meters":{"soc":42,"main_relay_state":0}}`))
	}))
	defer srv.Close()
	c := &Collector{cfg: &Config{}, envoy: &lib.Client{EnvoyIP: strings.TrimPrefix(srv.URL, "https://"), HTTPClient: srv.Client()}}
	soc, grid := c.collectBatteryAndGrid(context.Background())
	if soc == nil || *soc != 42 || grid == nil || *grid != 0 {
		t.Errorf("soc=%v grid=%v, want 42 and 0 (islanded)", soc, grid)
	}
}

func TestCollectBatteryAndGridUnexpectedErrorIsNotFatal(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := &Collector{cfg: &Config{}, envoy: &lib.Client{EnvoyIP: strings.TrimPrefix(srv.URL, "https://"), HTTPClient: srv.Client()}}
	if soc, grid := c.collectBatteryAndGrid(context.Background()); soc != nil || grid != nil {
		t.Errorf("soc=%v grid=%v", soc, grid)
	}
}

func TestMergeSnapshotBatteryAndGrid(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prev := Snapshot{UpdatedAt: t0}
	got := mergeSnapshot(prev, collectResult{batterySOC: 55, batteryOK: true}, t0.Add(time.Minute))
	if !got.HaveBattery || got.BatterySOC != 55 || got.HaveGrid || !got.UpdatedAt.After(t0) {
		t.Errorf("battery only: %+v", got)
	}
	got = mergeSnapshot(got, collectResult{gridConnected: 0, gridOK: true}, t0.Add(2*time.Minute))
	if !got.HaveGrid || got.GridConnected != 0 || !got.HaveBattery || got.BatterySOC != 55 {
		t.Errorf("islanded grid should keep the earlier battery value: %+v", got)
	}
	// A failed round keeps the last known values.
	if kept := mergeSnapshot(got, collectResult{}, t0.Add(3*time.Minute)); !reflect.DeepEqual(kept, got) {
		t.Errorf("failed round changed the snapshot: %+v", kept)
	}
}

func TestServeMetricsBatteryAndGrid(t *testing.T) {
	col := &Collector{}
	body := scrape(t, col)
	if strings.Contains(body, "enphase_battery_soc_percent") || strings.Contains(body, "enphase_grid_connected") {
		t.Error("unknown battery and grid state must not be exported as zero")
	}
	col.mu.Lock()
	col.snap = Snapshot{BatterySOC: 61.5, HaveBattery: true, GridConnected: 0, HaveGrid: true}
	col.mu.Unlock()
	body = scrape(t, col)
	for _, want := range []string{"enphase_battery_soc_percent 61.5", "enphase_grid_connected 0"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}
