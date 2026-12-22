package cmd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/export"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

// useExportEnv points the CLI at a mock Envoy and resets the export flags.
func useExportEnv(t *testing.T) {
	t.Helper()
	useMockEnvoy(t, mockenvoy.Metered)
	oSinks, oOnce, oInt, oCloud, oListen := exportSinks, exportOnce, exportInterval, exportCloudInterval, exportListen
	oEnvoy, oAPI, oTok, oCfg, oRate := envoyIP, apiKey, accessToken, loadedConfig, ratePerKWh
	envoyIP, apiKey, accessToken, loadedConfig, ratePerKWh = "mock-envoy", "", "", nil, 0
	exportSinks, exportOnce, exportInterval, exportCloudInterval, exportListen = nil, true, time.Minute, 30*time.Minute, "127.0.0.1:0"
	t.Cleanup(func() {
		exportSinks, exportOnce, exportInterval, exportCloudInterval, exportListen = oSinks, oOnce, oInt, oCloud, oListen
		envoyIP, apiKey, accessToken, loadedConfig, ratePerKWh = oEnvoy, oAPI, oTok, oCfg, oRate
	})
}

func influxServer(t *testing.T, status int, hits *atomic.Int32, last *string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		b, _ := io.ReadAll(r.Body)
		*last = string(b)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ENPHASE_INFLUX_URL", srv.URL)
	t.Setenv("ENPHASE_INFLUX_TOKEN", "tok")
	t.Setenv("ENPHASE_INFLUX_ORG", "org")
	t.Setenv("ENPHASE_INFLUX_BUCKET", "bkt")
}

func TestExportOncePrometheusPrintsMetrics(t *testing.T) {
	useExportEnv(t)
	exportSinks = []string{"prometheus"}
	out, err := runCmd(t, exportCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"enphase_current_power_watts", "enphase_consumption_watts", "enphase_inverter_watts{serial="} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestExportOnceWritesToInfluxAndReportsJSON(t *testing.T) {
	useExportEnv(t)
	var hits atomic.Int32
	var body string
	influxServer(t, 204, &hits, &body)
	exportSinks = []string{"influx", "INFLUX"} // duplicates (any case) are written once
	out, err := runCmd(t, exportCmd)
	if err != nil || !strings.Contains(out, "Wrote 1 snapshot to influx") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if hits.Load() != 1 || !strings.HasPrefix(body, "enphase ") || !strings.Contains(body, "consumption_w=") {
		t.Errorf("hits=%d body=%q", hits.Load(), body)
	}
	outputFormat = outputJSON
	out, err = runCmd(t, exportCmd)
	if err != nil || !strings.Contains(out, `"schema_version": 1`) || !strings.Contains(out, `"snapshot"`) {
		t.Errorf("json: %q %v", out, err)
	}
}

func TestExportOneFailingSinkDoesNotBlockOthers(t *testing.T) {
	useExportEnv(t)
	var hits atomic.Int32
	var body string
	influxServer(t, 401, &hits, &body)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(100) }))
	defer good.Close()
	t.Setenv("ENPHASE_OTLP_URL", good.URL)
	exportSinks = []string{"influx", "otlp"}
	_, err := runCmd(t, exportCmd)
	if err == nil || !strings.Contains(err.Error(), "influx") || strings.Contains(err.Error(), "otlp") {
		t.Errorf("only influx should fail: %v", err)
	}
	if hits.Load() != 101 {
		t.Errorf("hits = %d; the 401 sink (1) and the healthy sink (100) must both be called", hits.Load())
	}
}

func TestExportValidation(t *testing.T) {
	tests := []struct {
		name string
		set  func(t *testing.T)
		want string
	}{
		{"no sink", func(*testing.T) {}, "at least one --sink"},
		{"unknown sink", func(*testing.T) { exportSinks = []string{"kafka"} }, `unknown sink "kafka"`},
		{"missing influx settings", func(t *testing.T) {
			exportSinks = []string{"influx"}
			t.Setenv("ENPHASE_INFLUX_URL", "")
			t.Setenv("ENPHASE_INFLUX_TOKEN", "")
		}, "ENPHASE_INFLUX_URL"},
		{"missing otlp url", func(t *testing.T) { exportSinks = []string{"otlp"}; t.Setenv("ENPHASE_OTLP_URL", "") }, "ENPHASE_OTLP_URL"},
		{"missing pvoutput", func(t *testing.T) {
			exportSinks = []string{"pvoutput"}
			t.Setenv("ENPHASE_PVOUTPUT_API_KEY", "")
		}, "ENPHASE_PVOUTPUT_API_KEY"},
		{"interval too short", func(*testing.T) { exportSinks = []string{"prometheus"}; exportInterval = time.Second }, "--interval"},
		{"cloud interval too short", func(*testing.T) { exportSinks = []string{"prometheus"}; exportCloudInterval = time.Second }, "--cloud-interval"},
		{"nothing to export from", func(*testing.T) { exportSinks = []string{"prometheus"}; envoyIP = ""; localClient = nil }, "nothing to export from"},
	}
	for _, tt := range tests {
		useExportEnv(t)
		tt.set(t)
		if _, err := runCmd(t, exportCmd); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestExportSettingPrefersConfigOverEnv(t *testing.T) {
	useExportEnv(t)
	t.Setenv("ENPHASE_OTLP_URL", "from-env")
	if got := exportSetting("ENPHASE_OTLP_URL"); got != "from-env" {
		t.Errorf("env fallback = %q", got)
	}
	loadedConfig = &lib.Config{Vars: map[string]string{"ENPHASE_OTLP_URL": "from-file"}}
	if got := exportSetting("ENPHASE_OTLP_URL"); got != "from-file" {
		t.Errorf("config should win: %q", got)
	}
}

func TestExportLoopRunsOneCycleThenStopsOnCancel(t *testing.T) {
	useExportEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
		cancel() // stop after the first cycle's write
	}))
	defer srv.Close()
	t.Setenv("ENPHASE_INFLUX_URL", srv.URL)
	t.Setenv("ENPHASE_INFLUX_TOKEN", "tok")
	t.Setenv("ENPHASE_INFLUX_ORG", "org")
	t.Setenv("ENPHASE_INFLUX_BUCKET", "bkt")
	exportOnce = false
	exportSinks = []string{"influx", "prometheus"}
	if err := runExport(ctx); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Errorf("cycles = %d, want 1", hits.Load())
	}
}

func TestMetricsServerServesAndReportsHealth(t *testing.T) {
	prom := export.NewPrometheus()
	srv, addr, err := startMetricsServer("127.0.0.1:0", prom, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	get := func(path string) (int, string) {
		resp, err := http.Get("http://" + addr.String() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := get("/healthz"); code != http.StatusServiceUnavailable {
		t.Errorf("healthz before data = %d", code)
	}
	_ = prom.Write(context.Background(), export.Snapshot{Time: time.Now(), ProductionW: 5})
	if code, body := get("/healthz"); code != 200 || body != "ok\n" {
		t.Errorf("healthz fresh = %d %q", code, body)
	}
	if code, body := get("/metrics"); code != 200 || !strings.Contains(body, "enphase_current_power_watts 5") {
		t.Errorf("metrics = %d %q", code, body)
	}
	_ = prom.Write(context.Background(), export.Snapshot{Time: time.Now().Add(-2 * time.Hour)})
	if code, _ := get("/healthz"); code != http.StatusServiceUnavailable {
		t.Errorf("healthz stale = %d", code)
	}
	if _, _, err := startMetricsServer(addr.String(), prom, time.Hour); err == nil {
		t.Error("a port already in use must fail clearly")
	}
}

func useHistory(t *testing.T) {
	t.Helper()
	oFmt, oCO2, oMonth, oYear, oRate := reportFormat, co2Factor, srecMonth, taxYear, ratePerKWh
	t.Cleanup(func() { reportFormat, co2Factor, srecMonth, taxYear, ratePerKWh = oFmt, oCO2, oMonth, oYear, oRate })
	reportFormat, co2Factor, srecMonth, taxYear = "", 0.4, "", 0
	days := make([]string, 400)
	for i := range days {
		days[i] = "2000"
	}
	useCloud(t, routes{
		systemPath + "/energy_lifetime":      `{"system_id":123,"start_date":"2025-01-01","production":[` + strings.Join(days, ",") + `]}`,
		systemPath + "/consumption_lifetime": `{"system_id":123,"start_date":"2025-01-01","consumption":[` + strings.Join(days, ",") + `]}`,
	}, http.StatusOK)
}

func TestReportSRECAndTaxCommands(t *testing.T) {
	useHistory(t)
	srecMonth = "2025-03"
	out, err := runCmd(t, reportSRECCmd)
	if err != nil || !strings.Contains(out, "Production in month:") || !strings.Contains(out, "62.000 kWh") {
		t.Fatalf("srec: %q %v", out, err)
	}
	outputFormat = outputJSON
	out, err = runCmd(t, reportSRECCmd)
	if err != nil || !strings.Contains(out, `"schema_version": 1`) || !strings.Contains(out, `"month_kwh": 62`) {
		t.Errorf("srec json: %q %v", out, err)
	}
	outputFormat = "text"
	taxYear, ratePerKWh = 2025, 0.5
	out, err = runCmd(t, reportTaxCmd)
	if err != nil || !strings.Contains(out, "Annual production summary for 2025") || !strings.Contains(out, "Total: 730.0 kWh") || !strings.Contains(out, "Value at 0.50") {
		t.Errorf("tax: %q %v", out, err)
	}
	outputFormat = outputJSON
	out, err = runCmd(t, reportTaxCmd)
	if err != nil || !strings.Contains(out, `"schema_version": 1`) || !strings.Contains(out, `"total_kwh": 730`) {
		t.Errorf("tax json: %q %v", out, err)
	}
	srecMonth = "nope"
	if _, err := runCmd(t, reportSRECCmd); err == nil {
		t.Error("bad month should fail")
	}
	taxYear = 2010
	if _, err := runCmd(t, reportTaxCmd); err == nil {
		t.Error("year without data should fail")
	}
}

func TestReportWeekAndMonthFormats(t *testing.T) {
	useHistory(t)
	weekDays = 3
	reportFormat = "csv"
	out, err := runCmd(t, reportWeekCmd)
	if err != nil || !strings.HasPrefix(out, "date,production_kwh,consumption_kwh,net_kwh") || strings.Count(out, "\n") != 4 {
		t.Errorf("week csv: %q %v", out, err)
	}
	reportFormat = "md"
	if out, err = runCmd(t, reportMonthCmd, "2025-03"); err != nil || !strings.HasPrefix(out, "# Production report: 2025-03") || !strings.Contains(out, "CO2 avoided (estimate)") {
		t.Errorf("month md: %q %v", out, err)
	}
	reportFormat = "html"
	if out, err = runCmd(t, reportMonthCmd, "2025-03"); err != nil || !strings.Contains(out, "<svg") || !strings.Contains(out, "<table>") {
		t.Errorf("month html: %q %v", out, err)
	}
	reportFormat = "pdf"
	if _, err = runCmd(t, reportWeekCmd); err == nil || !strings.Contains(err.Error(), "invalid --format") {
		t.Errorf("bad format: %v", err)
	}
	reportFormat = "csv"
	outputFormat = outputJSON
	if _, err = runCmd(t, reportMonthCmd, "2025-03"); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Errorf("format + json: %v", err)
	}
}
