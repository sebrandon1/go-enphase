package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func scrape(t *testing.T, col *Collector) string {
	t.Helper()
	w := httptest.NewRecorder()
	ServeMetrics(col).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	return w.Body.String()
}

func TestServeMetricsSnapshotValues(t *testing.T) {
	col := &Collector{}
	col.mu.Lock()
	col.snap = Snapshot{
		CurrentPowerW:    4200.5,
		EnergyTodayWh:    12000,
		EnergyLifetimeWh: 9876543,
		NetPowerW:        -150.25,
		InverterWatts:    map[string]float64{"SN1": 250.5},
	}
	col.mu.Unlock()

	body := scrape(t, col)
	for _, want := range []string{
		"# TYPE enphase_current_power_watts gauge",
		"enphase_current_power_watts 4200.5",
		"enphase_energy_today_wh 12000",
		"# TYPE enphase_energy_lifetime_wh counter",
		"enphase_energy_lifetime_wh 9.876543e+06",
		"enphase_net_power_watts -150.25",
		`enphase_inverter_watts{serial="SN1"} 250.5`,
		"go_goroutines",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in metrics output", want)
		}
	}
}

func TestServeMetricsNoInverters(t *testing.T) {
	body := scrape(t, &Collector{})
	if strings.Contains(body, "enphase_inverter_watts{") {
		t.Error("expected no inverter series when none reported")
	}
	if !strings.Contains(body, "enphase_current_power_watts 0") {
		t.Error("expected zero-valued current power gauge")
	}
}

func TestServeMetricsDropsStaleInverter(t *testing.T) {
	col := &Collector{}
	col.mu.Lock()
	col.snap.InverterWatts = map[string]float64{"SN1": 1, "SN2": 2}
	col.mu.Unlock()
	if !strings.Contains(scrape(t, col), `serial="SN2"`) {
		t.Fatal("expected SN2 before removal")
	}
	col.mu.Lock()
	col.snap.InverterWatts = map[string]float64{"SN1": 1}
	col.mu.Unlock()
	if strings.Contains(scrape(t, col), `serial="SN2"`) {
		t.Error("expected SN2 series to disappear after it stops reporting")
	}
}
