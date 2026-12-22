package export

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockcloud"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

var t0 = time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)

func fullSnap() Snapshot {
	return Snapshot{
		Time: t0, SystemID: "1234567", ProductionW: 4200.5, ConsumptionW: ptr(1800), NetW: ptr(2400.5),
		EnergyTodayWh: 12000, EnergyLifetimeWh: 9876543, BatteryPercent: ptr(81.5), ValueUSD: ptr(1.8),
		InverterWatts: map[string]float64{"SN2": 200, "SN1": 250.5},
	}
}

type fakeSink struct {
	name  string
	err   error
	calls int
}

func (f *fakeSink) Name() string                          { return f.name }
func (f *fakeSink) Write(context.Context, Snapshot) error { f.calls++; return f.err }
func (f *fakeSink) Close() error                          { return f.err }

func TestFanoutIsolatesFailures(t *testing.T) {
	bad := &fakeSink{name: "influx", err: errors.New("down")}
	good := &fakeSink{name: "otlp"}
	also := &fakeSink{name: "pvoutput", err: errors.New("rate")}
	f := Fanout{bad, good, also}
	err := f.Write(context.Background(), fullSnap())
	if good.calls != 1 || bad.calls != 1 || also.calls != 1 {
		t.Errorf("every sink must be written: %d %d %d", bad.calls, good.calls, also.calls)
	}
	if err == nil || !strings.Contains(err.Error(), "influx: down") || !strings.Contains(err.Error(), "pvoutput: rate") || strings.Contains(err.Error(), "otlp") {
		t.Errorf("err = %v", err)
	}
	if f.Names() != "influx, otlp, pvoutput" {
		t.Errorf("names = %q", f.Names())
	}
	if err := f.Close(); err == nil || !strings.Contains(err.Error(), "influx") {
		t.Errorf("close = %v", err)
	}
	if err := (Fanout{good}).Write(context.Background(), fullSnap()); err != nil {
		t.Error(err)
	}
}

func TestPrometheusText(t *testing.T) {
	p := NewPrometheus()
	var sb strings.Builder
	_ = p.WriteText(&sb)
	if !strings.Contains(sb.String(), "no data") {
		t.Errorf("before first write: %q", sb.String())
	}
	if _, ok := p.Staleness(t0); ok {
		t.Error("no staleness before data")
	}
	_ = p.Write(context.Background(), fullSnap())
	sb.Reset()
	_ = p.WriteText(&sb)
	out := sb.String()
	for _, want := range []string{
		"# TYPE enphase_current_power_watts gauge", "enphase_current_power_watts 4200.5",
		"# TYPE enphase_energy_lifetime_wh counter", "enphase_energy_lifetime_wh 9.876543e+06",
		"enphase_consumption_watts 1800", "enphase_net_power_watts 2400.5", "enphase_battery_charge_percent 81.5",
		"enphase_production_value_usd 1.8", "enphase_last_collection_timestamp_seconds 1.7803",
		`enphase_inverter_watts{serial="SN1"} 250.5`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Index(out, `serial="SN1"`) > strings.Index(out, `serial="SN2"`) {
		t.Error("inverters must be sorted for stable output")
	}
	if age, ok := p.Staleness(t0.Add(time.Minute)); !ok || age != time.Minute {
		t.Errorf("staleness = %v %v", age, ok)
	}
	// Absent sources are omitted, not exported as zero.
	_ = p.Write(context.Background(), Snapshot{Time: t0, ProductionW: 1})
	sb.Reset()
	_ = p.WriteText(&sb)
	for _, absent := range []string{"consumption", "battery", "value_usd", "inverter"} {
		if strings.Contains(sb.String(), absent) {
			t.Errorf("%s should be absent:\n%s", absent, sb.String())
		}
	}
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || rec.Code != 200 {
		t.Errorf("handler: %d %v", rec.Code, rec.Header())
	}
	if p.Name() != "prometheus" || p.Close() != nil {
		t.Error("name/close")
	}
}

func TestLineProtocol(t *testing.T) {
	got := LineProtocol(fullSnap())
	want := "enphase,system=1234567 production_w=4200.5,energy_today_wh=12000,energy_lifetime_wh=9876543,consumption_w=1800,net_w=2400.5,battery_charge_percent=81.5,production_value_usd=1.8 " + "1780317000\n" +
		"enphase_inverter,system=1234567,serial=SN1 watts=250.5 1780317000\n" +
		"enphase_inverter,system=1234567,serial=SN2 watts=200 1780317000\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Tag escaping and omitted optionals.
	s := Snapshot{Time: t0, SystemID: "a b,c=d", ProductionW: 1}
	if got := LineProtocol(s); !strings.HasPrefix(got, `enphase,system=a\ b\,c\=d production_w=1,`) || strings.Contains(got, "consumption") {
		t.Errorf("escaped = %q", got)
	}
	if got := LineProtocol(Snapshot{Time: t0}); strings.Contains(got, ",system=") {
		t.Errorf("no system tag expected: %q", got)
	}
}

func recorder(t *testing.T, statuses ...int) (*httptest.Server, *[]*http.Request, *[]string) {
	t.Helper()
	var reqs []*http.Request
	var bodies []string
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reqs, bodies = append(reqs, r), append(bodies, string(b))
		i := int(n.Add(1)) - 1
		code := 200
		if i < len(statuses) {
			code = statuses[i]
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte("body-" + http.StatusText(code)))
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs, &bodies
}

func fastPoster(p *poster) { p.sleep = func(context.Context, time.Duration) error { return nil } }

func TestInfluxWritesWithAuthAndRetries(t *testing.T) {
	srv, reqs, bodies := recorder(t, 503, 429, 204)
	in, err := NewInflux(srv.URL+"/", "secret-token", "my org", "solar", nil)
	if err != nil {
		t.Fatal(err)
	}
	fastPoster(in.p)
	if err := in.Write(context.Background(), fullSnap()); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (two retries)", len(*reqs))
	}
	r := (*reqs)[2]
	if r.URL.Path != "/api/v2/write" || r.URL.Query().Get("org") != "my org" || r.URL.Query().Get("bucket") != "solar" || r.URL.Query().Get("precision") != "s" {
		t.Errorf("url = %s", r.URL)
	}
	if r.Header.Get("Authorization") != "Token secret-token" || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("headers = %v", r.Header)
	}
	if (*bodies)[2] != LineProtocol(fullSnap()) {
		t.Errorf("body = %q", (*bodies)[2])
	}
	if in.Name() != "influx" || in.Close() != nil {
		t.Error("name/close")
	}
}

func TestInfluxDoesNotRetryClientErrorsOrLeakSecrets(t *testing.T) {
	srv, reqs, _ := recorder(t, 401, 401, 401)
	in, _ := NewInflux(srv.URL, "secret-token", "o", "b", nil)
	fastPoster(in.p)
	err := in.Write(context.Background(), fullSnap())
	if err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("err = %v", err)
	}
	if len(*reqs) != 1 {
		t.Errorf("a 401 must not be retried; requests = %d", len(*reqs))
	}
	if strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), srv.URL) {
		t.Errorf("error leaks credentials or URL: %v", err)
	}
}

func TestRetriesGiveUpAndRespectContext(t *testing.T) {
	srv, reqs, _ := recorder(t, 500, 500, 500, 500)
	in, _ := NewInflux(srv.URL, "t", "o", "b", nil)
	fastPoster(in.p)
	if err := in.Write(context.Background(), fullSnap()); err == nil || !strings.Contains(err.Error(), "giving up after 3 attempts") || len(*reqs) != 3 {
		t.Errorf("err=%v requests=%d", err, len(*reqs))
	}
	// A canceled context stops the backoff wait.
	srv2, _, _ := recorder(t, 500, 500)
	in2, _ := NewInflux(srv2.URL, "t", "o", "b", nil)
	ctx, cancel := context.WithCancel(context.Background())
	in2.p.sleep = func(c context.Context, _ time.Duration) error { cancel(); return c.Err() }
	if err := in2.Write(ctx, fullSnap()); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	// A dead server is a network error that is retried, without echoing the URL.
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	in3, _ := NewInflux(url, "t", "o", "b", nil)
	fastPoster(in3.p)
	if err := in3.Write(context.Background(), fullSnap()); err == nil || strings.Contains(err.Error(), url) || !strings.Contains(err.Error(), "network error") {
		t.Errorf("err = %v", err)
	}
	// A malformed URL fails without a request.
	in4, _ := NewInflux("http://[::1", "t", "o", "b", nil)
	if err := in4.Write(context.Background(), fullSnap()); err == nil || !strings.Contains(err.Error(), "invalid sink URL") {
		t.Errorf("err = %v", err)
	}
}

func TestSinkConstructorsValidate(t *testing.T) {
	if _, err := NewInflux("http://x", "", "o", "b", nil); err == nil || !strings.Contains(err.Error(), "ENPHASE_INFLUX_TOKEN") {
		t.Errorf("influx: %v", err)
	}
	if _, err := NewOTLP("", "", nil); err == nil || !strings.Contains(err.Error(), "ENPHASE_OTLP_URL") {
		t.Errorf("otlp: %v", err)
	}
	if _, err := NewPVOutput("", "1", nil); err == nil || !strings.Contains(err.Error(), "ENPHASE_PVOUTPUT_API_KEY") {
		t.Errorf("pvoutput: %v", err)
	}
}

func TestOTLPPayloadAndAuth(t *testing.T) {
	srv, reqs, bodies := recorder(t)
	o, _ := NewOTLP(srv.URL, "tok", nil)
	if err := o.Write(context.Background(), fullSnap()); err != nil {
		t.Fatal(err)
	}
	r := (*reqs)[0]
	if r.URL.Path != "/v1/metrics" || r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request = %s %v", r.URL.Path, r.Header)
	}
	var doc struct {
		ResourceMetrics []struct {
			Resource struct {
				Attributes []struct {
					Key   string
					Value map[string]string
				}
			}
			ScopeMetrics []struct {
				Metrics []struct {
					Name  string
					Unit  string
					Gauge struct {
						DataPoints []struct {
							AsDouble     float64
							TimeUnixNano string
							Attributes   []struct{ Key string }
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte((*bodies)[0]), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, (*bodies)[0])
	}
	rm := doc.ResourceMetrics[0]
	if rm.Resource.Attributes[0].Key != "service.name" || rm.Resource.Attributes[0].Value["stringValue"] != "go-enphase" || len(rm.Resource.Attributes) != 2 {
		t.Errorf("resource = %+v", rm.Resource)
	}
	names := map[string]bool{}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		names[m.Name] = true
		dp := m.Gauge.DataPoints[0]
		if dp.TimeUnixNano != "1780317000000000000" {
			t.Errorf("%s time = %q (must be a string of nanoseconds)", m.Name, dp.TimeUnixNano)
		}
		if m.Name == "enphase.power.production" && (dp.AsDouble != 4200.5 || m.Unit != "W") {
			t.Errorf("production = %+v", m)
		}
	}
	for _, want := range []string{"enphase.energy.lifetime", "enphase.power.consumption", "enphase.battery.charge", "enphase.inverter.power", "enphase.production.value"} {
		if !names[want] {
			t.Errorf("missing metric %s", want)
		}
	}
	// No token means no auth header.
	srv2, reqs2, _ := recorder(t)
	o2, _ := NewOTLP(srv2.URL, "", nil)
	_ = o2.Write(context.Background(), Snapshot{Time: t0})
	if (*reqs2)[0].Header.Get("Authorization") != "" {
		t.Error("unexpected auth header")
	}
	if o.Name() != "otlp" || o.Close() != nil {
		t.Error("name/close")
	}
}

func TestPVOutputUploadAndRateCap(t *testing.T) {
	srv, reqs, bodies := recorder(t)
	old := PVOutputURL
	PVOutputURL = srv.URL + "/service/r2/addstatus.jsp"
	defer func() { PVOutputURL = old }()
	pv, _ := NewPVOutput("api-key", "98765", nil)
	if err := pv.Write(context.Background(), fullSnap()); err != nil {
		t.Fatal(err)
	}
	r := (*reqs)[0]
	if r.Header.Get("X-Pvoutput-Apikey") != "api-key" || r.Header.Get("X-Pvoutput-SystemId") != "98765" {
		t.Errorf("headers = %v", r.Header)
	}
	for _, want := range []string{"d=20260601", "t=12%3A30", "v1=12000", "v2=4200", "v4=1800"} {
		if !strings.Contains((*bodies)[0], want) {
			t.Errorf("body %q missing %q", (*bodies)[0], want)
		}
	}
	// A write two minutes later is skipped (cap), one past the interval goes through.
	later := fullSnap()
	later.Time = t0.Add(2 * time.Minute)
	_ = pv.Write(context.Background(), later)
	if len(*reqs) != 1 {
		t.Errorf("a write inside the minimum interval must be skipped; requests = %d", len(*reqs))
	}
	later.Time = t0.Add(6 * time.Minute)
	_ = pv.Write(context.Background(), later)
	if len(*reqs) != 2 {
		t.Errorf("requests = %d, want 2", len(*reqs))
	}
	// No consumption: v4 omitted.
	srv2, _, bodies2 := recorder(t)
	PVOutputURL = srv2.URL
	pv2, _ := NewPVOutput("k", "1", nil)
	_ = pv2.Write(context.Background(), Snapshot{Time: t0})
	if strings.Contains((*bodies2)[0], "v4=") {
		t.Errorf("body = %q", (*bodies2)[0])
	}
	if pv.Name() != "pvoutput" || pv.Close() != nil {
		t.Error("name/close")
	}
}

func TestPVOutputFailureDoesNotConsumeTheRateWindow(t *testing.T) {
	srv, reqs, _ := recorder(t, 403, 200)
	PVOutputURL = srv.URL
	defer func(old string) { PVOutputURL = old }(PVOutputURL)
	pv, _ := NewPVOutput("k", "1", nil)
	if err := pv.Write(context.Background(), fullSnap()); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
	if err := pv.Write(context.Background(), fullSnap()); err != nil || len(*reqs) != 2 {
		t.Errorf("a failed upload must be retried next time: err=%v requests=%d", err, len(*reqs))
	}
}

func cloudAndEnvoy(t *testing.T, fw mockenvoy.Firmware) (*lib.Client, *lib.Client) {
	t.Helper()
	cs := mockcloud.NewServer()
	t.Cleanup(cs.Close)
	old := lib.CloudBaseURL
	lib.CloudBaseURL = cs.URL
	t.Cleanup(func() { lib.CloudBaseURL = old })
	cloud, err := lib.NewClient("key", "token")
	if err != nil {
		t.Fatal(err)
	}
	es := mockenvoy.NewServer(mockenvoy.WithFirmware(fw))
	t.Cleanup(es.Close)
	return cloud, &lib.Client{EnvoyIP: es.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: es.HTTPClient()}
}

func TestCollectorMergesCloudAndEnvoy(t *testing.T) {
	cloud, envoy := cloudAndEnvoy(t, mockenvoy.Metered)
	c := &Collector{Cloud: cloud, Envoy: envoy, SystemID: mockcloud.SystemID, RatePerKWh: 0.5, Now: func() time.Time { return t0 }}
	s, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.EnergyTodayWh != 6100 || s.EnergyLifetimeWh != 4821000 || s.ProductionW <= 0 || s.ProductionW == 720 {
		t.Errorf("snapshot = %+v (Envoy power should win over cloud 720 W)", s)
	}
	if s.ConsumptionW == nil || s.NetW == nil || len(s.InverterWatts) == 0 {
		t.Errorf("metered gateway should report consumption, net and inverters: %+v", s)
	}
	if s.BatteryPercent != nil {
		t.Error("battery_count 0 must not report a battery")
	}
	if s.ValueUSD == nil || *s.ValueUSD != 6.1*0.5/2*2 && *s.ValueUSD != 3.05 {
		t.Errorf("value = %v, want 3.05", s.ValueUSD)
	}
	if s.SystemID != mockcloud.SystemID || !s.Time.Equal(t0) {
		t.Errorf("id/time: %+v", s)
	}
}

func TestCollectorCloudOnlyUsesCloudPower(t *testing.T) {
	cloud, _ := cloudAndEnvoy(t, mockenvoy.Metered)
	c := &Collector{Cloud: cloud, SystemID: mockcloud.SystemID, Now: func() time.Time { return t0 }}
	s, err := c.Collect(context.Background())
	if err != nil || s.ProductionW != 720 || s.ConsumptionW != nil || s.ValueUSD != nil {
		t.Errorf("s=%+v err=%v", s, err)
	}
}

func TestCollectorCloudIntervalGatesCloudCalls(t *testing.T) {
	cloud, envoy := cloudAndEnvoy(t, mockenvoy.Metered)
	now := t0
	c := &Collector{Cloud: cloud, Envoy: envoy, SystemID: mockcloud.SystemID, CloudEvery: 30 * time.Minute, Now: func() time.Time { return now }}
	first, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Within the interval the cloud is not polled, but its last values are carried and the Envoy is refreshed.
	lib.CloudBaseURL = "http://127.0.0.1:1" // would fail if it were called
	now = t0.Add(5 * time.Minute)
	s, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("no cloud call expected inside the interval: %v", err)
	}
	if s.EnergyTodayWh != first.EnergyTodayWh || !s.Time.Equal(now) {
		t.Errorf("carried values: %+v", s)
	}
	// After the interval the cloud is polled again (and fails here, which is reported).
	now = t0.Add(31 * time.Minute)
	if _, err := c.Collect(context.Background()); err == nil || !strings.Contains(err.Error(), "cloud summary") {
		t.Errorf("err = %v", err)
	}
}

func TestCollectorKeepsLastValuesWhenASourceFails(t *testing.T) {
	cloud, envoy := cloudAndEnvoy(t, mockenvoy.Metered)
	now := t0
	c := &Collector{Cloud: cloud, Envoy: envoy, SystemID: mockcloud.SystemID, Now: func() time.Time { return now }}
	first, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The cloud goes away; the Envoy keeps working.
	lib.CloudBaseURL = "http://127.0.0.1:1"
	now = t0.Add(time.Minute)
	s, err := c.Collect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "cloud summary") {
		t.Errorf("a failing source should be reported: %v", err)
	}
	if s.EnergyTodayWh != first.EnergyTodayWh || !s.Time.Equal(now) {
		t.Errorf("last cloud values kept and time advanced: %+v", s)
	}
	// Everything fails: the previous snapshot is returned unchanged with the error.
	envoy.EnvoyIP = "127.0.0.1:1"
	now = t0.Add(2 * time.Minute)
	s, err = c.Collect(context.Background())
	if err == nil || !s.Time.Equal(t0.Add(time.Minute)) {
		t.Errorf("all-failed: s.Time=%v err=%v", s.Time, err)
	}
}

func TestCollectorNeedsASource(t *testing.T) {
	if _, err := (&Collector{}).Collect(context.Background()); err == nil || !strings.Contains(err.Error(), "nothing to collect") {
		t.Errorf("err = %v", err)
	}
	// Cloud client without a system ID is never polled.
	cloud, _ := cloudAndEnvoy(t, mockenvoy.Metered)
	if _, err := (&Collector{Cloud: cloud}).Collect(context.Background()); err == nil {
		t.Error("a cloud client with no system id has nothing to poll")
	}
}

func TestCollectorNonMeteredHasNoConsumption(t *testing.T) {
	_, envoy := cloudAndEnvoy(t, mockenvoy.NonMetered)
	s, err := (&Collector{Envoy: envoy, Now: func() time.Time { return t0 }}).Collect(context.Background())
	if err != nil || s.ConsumptionW != nil || s.NetW != nil || s.ProductionW <= 0 {
		t.Errorf("s=%+v err=%v", s, err)
	}
}
