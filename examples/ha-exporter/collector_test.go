package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// captureStderr runs f and returns anything written to os.Stderr.
func captureStderr(f func()) string {
	orig := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	f()

	w.Close()
	os.Stderr = orig

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	return buf.String()
}

func TestMergeSnapshot(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	prev := Snapshot{
		CurrentPowerW:    1000,
		EnergyTodayWh:    5000,
		EnergyLifetimeWh: 100000,
		NetPowerW:        800,
		UpdatedAt:        t0,
	}

	tests := []struct {
		name        string
		res         collectResult
		wantPower   float64
		wantToday   float64
		wantUpdated bool // true = UpdatedAt should advance to t1
	}{
		{
			name:        "all sources fail — values and UpdatedAt unchanged",
			res:         collectResult{},
			wantPower:   1000,
			wantToday:   5000,
			wantUpdated: false,
		},
		{
			name: "cloud succeeds — energy values update, UpdatedAt advances",
			res: collectResult{
				cloudPower: 1200, energyToday: 6000, energyLifetime: 110000,
				cloudOK: true,
			},
			wantPower:   1200, // cloud power used because envoyOK=false
			wantToday:   6000,
			wantUpdated: true,
		},
		{
			name: "envoy succeeds, cloud fails — power updates, energy retained",
			res: collectResult{
				envoyPower: 1500, netPower: 300,
				envoyOK: true,
			},
			wantPower:   1500,
			wantToday:   5000, // cloud failed, retain previous
			wantUpdated: true,
		},
		{
			name: "both succeed — envoy power wins",
			res: collectResult{
				cloudPower: 1200, energyToday: 6000, energyLifetime: 110000, cloudOK: true,
				envoyPower: 1500, netPower: 300, envoyOK: true,
			},
			wantPower:   1500, // envoy wins
			wantToday:   6000,
			wantUpdated: true,
		},
		{
			name: "envoy power is zero (night) — still updates",
			res: collectResult{
				envoyPower: 0, netPower: -200,
				envoyOK: true,
			},
			wantPower:   0,
			wantToday:   5000,
			wantUpdated: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeSnapshot(prev, tt.res, t1)
			if got.CurrentPowerW != tt.wantPower {
				t.Errorf("CurrentPowerW = %.0f, want %.0f", got.CurrentPowerW, tt.wantPower)
			}
			if got.EnergyTodayWh != tt.wantToday {
				t.Errorf("EnergyTodayWh = %.0f, want %.0f", got.EnergyTodayWh, tt.wantToday)
			}
			if tt.wantUpdated && !got.UpdatedAt.Equal(t1) {
				t.Errorf("UpdatedAt = %v, want %v", got.UpdatedAt, t1)
			}
			if !tt.wantUpdated && !got.UpdatedAt.Equal(t0) {
				t.Errorf("UpdatedAt should not advance: got %v, want %v", got.UpdatedAt, t0)
			}
		})
	}
}

func TestNewCollectorWarnsWhenCloudUnconfigured(t *testing.T) {
	cfg := &Config{} // no APIKey or AccessToken

	out := captureStderr(func() {
		_, _ = NewCollector(cfg, "")
	})

	if !strings.Contains(out, "cloud client not configured") {
		t.Errorf("expected cloud-not-configured warning, got: %s", out)
	}
}

func TestNewCollectorWarnsWhenEnvoyUnconfigured(t *testing.T) {
	cfg := &Config{
		APIKey:      "key",
		AccessToken: "token",
		SystemID:    "12345",
		// no EnvoyIP
	}

	out := captureStderr(func() {
		_, _ = NewCollector(cfg, "")
	})

	if !strings.Contains(out, "Envoy client not configured") {
		t.Errorf("expected envoy-not-configured warning, got: %s", out)
	}
}

func TestNewCollectorWarnsWhenSystemIDMissing(t *testing.T) {
	cfg := &Config{
		APIKey:      "key",
		AccessToken: "token",
		// no SystemID, no EnvoyIP
	}

	out := captureStderr(func() {
		_, _ = NewCollector(cfg, "")
	})

	if !strings.Contains(out, "system_id is not set") {
		t.Errorf("expected system_id warning, got: %s", out)
	}
}

func TestCloudDue(t *testing.T) {
	c := &Collector{cloudInterval: 15 * time.Minute}
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if !c.cloudDue(start) {
		t.Error("expected cloudDue on first call")
	}
	if c.cloudDue(start.Add(14*time.Minute + 59*time.Second)) {
		t.Error("expected cloudDue false before the interval passes")
	}
	if !c.cloudDue(start.Add(15 * time.Minute)) {
		t.Error("expected cloudDue true once the interval has passed")
	}
	// The attempt time moved forward, so the next window starts from the second poll.
	if c.cloudDue(start.Add(20 * time.Minute)) {
		t.Error("expected cloudDue false within the interval after the second poll")
	}
}

func TestCloudDueZeroIntervalAlwaysPolls(t *testing.T) {
	c := &Collector{}
	now := time.Now()
	for i := 0; i < 3; i++ {
		if !c.cloudDue(now) {
			t.Fatalf("expected cloudDue on call %d with no interval configured", i)
		}
	}
}

func TestNewCollectorRejectsInvalidCloudPollInterval(t *testing.T) {
	for _, in := range []string{"soon", "0s", "-1m"} {
		if _, err := NewCollector(&Config{CloudPollInterval: in}, ""); err == nil {
			t.Errorf("expected error for cloud_poll_interval %q", in)
		}
	}
}

func TestNewCollectorParsesCloudPollInterval(t *testing.T) {
	col, err := NewCollector(&Config{CloudPollInterval: "15m"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if col.cloudInterval != 15*time.Minute {
		t.Errorf("cloudInterval = %v, want 15m", col.cloudInterval)
	}
}
