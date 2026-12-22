package lib

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testSite() Site {
	return Site{Lat: 40.7128, Lon: -74.0060, KWPeak: 10, Tilt: 30, Azimuth: 0, LossFactor: 0.1}
}

func day(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func TestSiteValidateAndParse(t *testing.T) {
	if err := testSite().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []struct {
		name string
		mut  func(*Site)
		want string
	}{
		{"lat range", func(s *Site) { s.Lat = 91 }, "latitude"},
		{"unset location", func(s *Site) { s.Lat, s.Lon = 0, 0 }, "latitude"},
		{"lon range", func(s *Site) { s.Lon = 181 }, "longitude"},
		{"kwp", func(s *Site) { s.KWPeak = 0 }, "kw_peak"},
		{"tilt", func(s *Site) { s.Tilt = 91 }, "tilt"},
		{"azimuth", func(s *Site) { s.Azimuth = -181 }, "azimuth"},
		{"loss high", func(s *Site) { s.LossFactor = 1 }, "loss"},
		{"loss negative", func(s *Site) { s.LossFactor = -0.1 }, "loss"},
	}
	for _, tt := range bad {
		s := testSite()
		tt.mut(&s)
		if err := s.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	s, err := ParseSite("40.7128", "-74.006", "8.5", "", "", "")
	if err != nil || s.Tilt != 30 || s.Azimuth != 0 || s.LossFactor != DefaultLossFactor || s.KWPeak != 8.5 {
		t.Errorf("defaults: %+v %v", s, err)
	}
	if _, err := ParseSite("x", "1", "1", "", "", ""); err == nil || !strings.Contains(err.Error(), "not a number") {
		t.Errorf("non-numeric: %v", err)
	}
	if _, err := ParseSite("", "", "", "", "", ""); err == nil {
		t.Error("an empty site must be invalid")
	}
	if lat, lon := testSite().RoundedCoords(); lat != 40.71 || lon != -74.01 {
		t.Errorf("rounded = %v, %v", lat, lon)
	}
}

func TestOpenMeteoComputesExpectedAndSendsOnlyRoundedCoords(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"hourly":{"time":["2026-06-01T11:00","2026-06-01T12:00","2026-06-02T12:00","2026-06-02T13:00"],
			"global_tilted_irradiance":[500,700,null,400]}}`))
	}))
	defer srv.Close()
	old := OpenMeteoForecastURL
	OpenMeteoForecastURL = srv.URL
	defer func() { OpenMeteoForecastURL = old }()

	om := OpenMeteo{Now: func() time.Time { return day("2026-06-10") }}
	out, err := om.DailyExpectedWh(context.Background(), testSite(), day("2026-06-01"), day("2026-06-02"))
	if err != nil {
		t.Fatal(err)
	}
	// Day 1: (500+700) x 10 kWp x 0.9 = 10800. Day 2: the null hour is skipped: 400 x 9 = 3600.
	if out["2026-06-01"] != 10800 || out["2026-06-02"] != 3600 {
		t.Errorf("out = %v", out)
	}
	if got.Get("latitude") != "40.71" || got.Get("longitude") != "-74.01" {
		t.Errorf("coordinates sent = %q, %q; want rounded", got.Get("latitude"), got.Get("longitude"))
	}
	for k := range got {
		switch k {
		case "latitude", "longitude", "hourly", "tilt", "azimuth", "start_date", "end_date", "timezone":
		default:
			t.Errorf("unexpected parameter %q sent to the provider", k)
		}
	}
	if got.Get("tilt") != "30" || got.Get("azimuth") != "0" || got.Get("hourly") != "global_tilted_irradiance" {
		t.Errorf("params = %v", got)
	}
}

func TestOpenMeteoUsesArchiveForOldDates(t *testing.T) {
	var hits [2]atomic.Int32
	mk := func(i int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits[i].Add(1)
			_, _ = w.Write([]byte(`{"hourly":{"time":[],"global_tilted_irradiance":[]}}`))
		}))
	}
	fc, ar := mk(0), mk(1)
	defer fc.Close()
	defer ar.Close()
	of, oa := OpenMeteoForecastURL, OpenMeteoArchiveURL
	OpenMeteoForecastURL, OpenMeteoArchiveURL = fc.URL, ar.URL
	defer func() { OpenMeteoForecastURL, OpenMeteoArchiveURL = of, oa }()

	om := OpenMeteo{Now: func() time.Time { return day("2026-06-10") }}
	_, _ = om.DailyExpectedWh(context.Background(), testSite(), day("2026-05-01"), day("2026-05-05"))
	_, _ = om.DailyExpectedWh(context.Background(), testSite(), day("2025-01-01"), day("2025-01-05"))
	if hits[0].Load() != 1 || hits[1].Load() != 1 {
		t.Errorf("forecast hits %d, archive hits %d; want 1 and 1", hits[0].Load(), hits[1].Load())
	}
}

func TestProviderFailures(t *testing.T) {
	site := testSite()
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"server error", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) }, "status 500"},
		{"rate limited", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "slow down", http.StatusTooManyRequests) }, "status 429"},
		{"not json", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) }, "parsing"},
		{"mismatched arrays", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"hourly":{"time":["2026-06-01T12:00"],"global_tilted_irradiance":[]}}`))
		}, "lengths differ"},
	}
	for _, tt := range cases {
		srv := httptest.NewServer(tt.handler)
		old := OpenMeteoForecastURL
		OpenMeteoForecastURL = srv.URL
		om := OpenMeteo{Now: func() time.Time { return day("2026-06-10") }}
		_, err := om.DailyExpectedWh(context.Background(), site, day("2026-06-01"), day("2026-06-02"))
		OpenMeteoForecastURL = old
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	// A provider that never answers stops at the context deadline, and the error omits the URL.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	old := OpenMeteoForecastURL
	OpenMeteoForecastURL = slow.URL
	defer func() { OpenMeteoForecastURL = old }()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	om := OpenMeteo{Now: func() time.Time { return day("2026-06-10") }}
	if _, err := om.DailyExpectedWh(ctx, site, day("2026-06-01"), day("2026-06-02")); err == nil || strings.Contains(err.Error(), "latitude") {
		t.Errorf("timeout err = %v", err)
	}
	// An invalid site is rejected before any request.
	if _, err := (OpenMeteo{}).DailyExpectedWh(context.Background(), Site{}, day("2026-06-01"), day("2026-06-02")); err == nil {
		t.Error("invalid site should fail")
	}
	if _, err := (ForecastSolar{}).DailyExpectedWh(context.Background(), Site{}, day("2026-06-01"), day("2026-06-02")); err == nil {
		t.Error("invalid site should fail")
	}
}

func TestForecastSolar(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"result":{"2026-06-01":40000,"2026-06-02":42000,"2026-06-09":1}}`))
	}))
	defer srv.Close()
	old := ForecastSolarURL
	ForecastSolarURL = srv.URL
	defer func() { ForecastSolarURL = old }()
	out, err := ForecastSolar{}.DailyExpectedWh(context.Background(), testSite(), day("2026-06-01"), day("2026-06-02"))
	if err != nil || len(out) != 2 || out["2026-06-02"] != 42000 {
		t.Errorf("out=%v err=%v", out, err)
	}
	if path != "/estimate/watthours/day/40.71/-74.01/30/0/10.000" {
		t.Errorf("path = %q", path)
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", http.StatusTooManyRequests) }))
	defer srv2.Close()
	ForecastSolarURL = srv2.URL
	if _, err := (ForecastSolar{}).DailyExpectedWh(context.Background(), testSite(), day("2026-06-01"), day("2026-06-02")); err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("err = %v", err)
	}
}

func TestNewProvider(t *testing.T) {
	for in, want := range map[string]string{"": "open-meteo", "open-meteo": "open-meteo", "forecast-solar": "forecast-solar"} {
		p, err := NewProvider(in)
		if err != nil || p.Name() != want {
			t.Errorf("%q: %v %v", in, p, err)
		}
	}
	if _, err := NewProvider("nope"); err == nil {
		t.Error("unknown provider should fail")
	}
}

type countingProvider struct {
	calls atomic.Int32
	out   map[string]float64
	err   error
}

func (c *countingProvider) Name() string { return "fake" }
func (c *countingProvider) DailyExpectedWh(context.Context, Site, time.Time, time.Time) (map[string]float64, error) {
	c.calls.Add(1)
	return c.out, c.err
}

func TestCachedProviderCachesOnlyCompletedDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "cache.json")
	inner := &countingProvider{out: map[string]float64{"2026-06-01": 100, "2026-06-02": 200, "2026-06-10": 999}}
	now := func() time.Time { return day("2026-06-10") }
	p := CachedProvider{Inner: inner, Cache: OpenForecastCache(path), Now: now}

	// The range includes today, which is never cached, so the provider is asked each time.
	for i := 0; i < 2; i++ {
		out, err := p.DailyExpectedWh(context.Background(), testSite(), day("2026-06-01"), day("2026-06-10"))
		if err != nil || out["2026-06-10"] != 999 {
			t.Fatalf("out=%v err=%v", out, err)
		}
	}
	if inner.calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 (today is open)", inner.calls.Load())
	}

	// A fully past range is served from disk by a fresh cache instance without calling the provider.
	p2 := CachedProvider{Inner: inner, Cache: OpenForecastCache(path), Now: now}
	out, err := p2.DailyExpectedWh(context.Background(), testSite(), day("2026-06-01"), day("2026-06-02"))
	if err != nil || out["2026-06-01"] != 100 || out["2026-06-02"] != 200 || inner.calls.Load() != 2 {
		t.Errorf("out=%v err=%v calls=%d", out, err, inner.calls.Load())
	}
	// A different site is a different key.
	other := testSite()
	other.KWPeak = 5
	_, _ = p2.DailyExpectedWh(context.Background(), other, day("2026-06-01"), day("2026-06-02"))
	if inner.calls.Load() != 3 {
		t.Errorf("a different site must miss the cache; calls = %d", inner.calls.Load())
	}
	if p.Name() != "fake" {
		t.Error("Name should pass through")
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("cache file: %v %v", st, err)
	}
}

func TestCachedProviderErrorsAndCorruptCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	inner := &countingProvider{err: errors.New("down")}
	p := CachedProvider{Inner: inner, Cache: OpenForecastCache(path), Now: func() time.Time { return day("2026-06-10") }}
	if _, err := p.DailyExpectedWh(context.Background(), testSite(), day("2026-06-01"), day("2026-06-02")); err == nil || err.Error() != "down" {
		t.Errorf("err = %v", err)
	}
	if OpenForecastCache(filepath.Join(t.TempDir(), "missing.json")).data == nil {
		t.Error("a missing file should give an empty cache")
	}
	if err := OpenForecastCache("/proc/nope/cache.json").Save(); err == nil {
		t.Error("an unwritable path should fail to save")
	}
}

func TestBuildPerformance(t *testing.T) {
	rows := []DailyRow{
		{Date: "2026-06-01", ProductionWh: 20000},
		{Date: "2026-06-02", ProductionWh: 10000},
		{Date: "2026-06-03", ProductionWh: 900},
		{Date: "2026-06-04", ProductionWh: 5000},
		{Date: "2026-06-05", ProductionWh: 5000},
		{Date: "2026-06-06", ProductionWh: 0},
	}
	expected := map[string]float64{
		"2026-06-01": 20000, // ratio 1.0
		"2026-06-02": 20000, // ratio 0.5 -> low
		"2026-06-03": 1000,  // below the 2000 minimum -> low-forecast, not low
		"2026-06-04": 0,     // zero expected: no ratio, no divide by zero
		// 06-05 has no expected value at all
		"2026-06-06": 10000, // zero production -> ratio 0 -> low
	}
	got := BuildPerformance(rows, expected, 0.75, 2000)
	flags := []string{"", FlagLow, FlagLowForecast, FlagLowForecast, "", FlagLow}
	for i, r := range got {
		if r.Flag != flags[i] {
			t.Errorf("row %d (%s) flag = %q, want %q", i, r.Date, r.Flag, flags[i])
		}
	}
	if got[0].Ratio == nil || *got[0].Ratio != 1 || got[3].Ratio != nil || got[4].ExpectedWh != nil {
		t.Errorf("ratios: %+v", got)
	}
	s := SummarizePerformance(got)
	// Scored: 06-01 (1.0), 06-02 (0.5), 06-06 (0.0).
	if s.Days != 3 || s.LowDays != 2 || s.AverageRatio != 0.5 || s.WeightedRatio != 30000.0/50000.0 {
		t.Errorf("summary = %+v", s)
	}
	if z := SummarizePerformance(nil); z != (PerformanceSummary{}) {
		t.Errorf("empty summary = %+v", z)
	}
}

func TestFormatPerformance(t *testing.T) {
	e, r := 20000.0, 0.5
	rows := []PerformanceRow{{Date: "2026-06-01", ActualWh: 10000, ExpectedWh: &e, Ratio: &r, Flag: FlagLow}}
	out := FormatPerformance(rows, SummarizePerformance(rows), "open-meteo", 0.75, nil)
	for _, w := range []string{"EXPECTED", "50%", "low", "Provider: open-meteo", "1 below 75%"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q:\n%s", w, out)
		}
	}
	// Provider down: actual-only table plus the reason.
	actual := []PerformanceRow{{Date: "2026-06-01", ActualWh: 10000}}
	out = FormatPerformance(actual, PerformanceSummary{}, "open-meteo", 0.75, errors.New("status 500"))
	if strings.Contains(out, "EXPECTED") || !strings.Contains(out, "10.0") || !strings.Contains(out, "status 500") || !strings.Contains(out, "actual production only") {
		t.Errorf("degraded:\n%s", out)
	}
	out = FormatPerformance(actual, PerformanceSummary{}, "forecast-solar", 0.75, nil)
	if !strings.Contains(out, "no expected values") {
		t.Errorf("no values:\n%s", out)
	}
}
