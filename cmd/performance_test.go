package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib"
)

func resetPerfFlags(t *testing.T) {
	t.Helper()
	d, p, th, mn := perfDays, perfProvider, perfThreshold, perfMinWh
	la, lo, kw, ti, az, lc := perfLat, perfLon, perfKWPeak, perfTilt, perfAzimuth, perfLoss
	origNoCache, origFmt, origCfg := noCache, outputFormat, configFile
	perfDays, perfProvider, perfThreshold, perfMinWh = 3, "open-meteo", 0.75, 2000
	perfLat, perfLon, perfKWPeak, perfTilt, perfAzimuth, perfLoss = "40.7128", "-74.0060", "10", "", "", "0"
	noCache = true // keep the on-disk cache out of tests
	t.Cleanup(func() {
		perfDays, perfProvider, perfThreshold, perfMinWh = d, p, th, mn
		perfLat, perfLon, perfKWPeak, perfTilt, perfAzimuth, perfLoss = la, lo, kw, ti, az, lc
		noCache, outputFormat, configFile = origNoCache, origFmt, origCfg
	})
}

// perfEnv serves three days of production ending yesterday: 20 kWh, 10 kWh, 0.9 kWh.
func perfEnv(t *testing.T) (dates []string) {
	t.Helper()
	yesterday := reportNow().AddDate(0, 0, -1)
	for i := 2; i >= 0; i-- {
		dates = append(dates, yesterday.AddDate(0, 0, -i).Format("2006-01-02"))
	}
	body := fmt.Sprintf(`{"start_date":%q,"system_id":1,"production":[20000,10000,900]}`, dates[0])
	useCloud(t, routes{"/api/v4/systems/" + testSystemID + "/energy_lifetime": body}, 200)
	return dates
}

func fakeOpenMeteo(t *testing.T, dates []string, seen *url.Values) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.URL.Query()
		}
		// One noon hour per day; loss 0 and 10 kWp make expected Wh = GTI x 10.
		body := fmt.Sprintf(`{"hourly":{"time":[%q,%q,%q],"global_tilted_irradiance":[2000,2000,100]}}`,
			dates[0]+"T12:00", dates[1]+"T12:00", dates[2]+"T12:00")
		_, _ = w.Write([]byte(body))
	}))
	old := lib.OpenMeteoForecastURL
	lib.OpenMeteoForecastURL = srv.URL
	t.Cleanup(func() { lib.OpenMeteoForecastURL = old; srv.Close() })
}

func TestPerformanceReport(t *testing.T) {
	resetPerfFlags(t)
	dates := perfEnv(t)
	var seen url.Values
	fakeOpenMeteo(t, dates, &seen)

	out, err := runCmd(t, reportPerformanceCmd)
	if err != nil {
		t.Fatal(err)
	}
	// 20 kWh/20 kWh = 100%; 10/20 = 50% (low); 0.9 kWh vs 1 kWh expected is under the minimum (low-forecast).
	for _, want := range []string{"EXPECTED", "100%", "50%", "low-forecast", "1 below 75%", "Scored 2 day(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// Only rounded coordinates and panel geometry leave the machine.
	if seen.Get("latitude") != "40.71" || seen.Get("longitude") != "-74.01" {
		t.Errorf("coordinates sent: %v", seen)
	}
	blob := seen.Encode()
	for _, secret := range []string{"key", "token", testSystemID} {
		if strings.Contains(strings.ReplaceAll(blob, "hourly", ""), secret) {
			t.Errorf("provider request contains %q: %s", secret, blob)
		}
	}

	outputFormat = outputJSON
	out, err = runCmd(t, reportPerformanceCmd)
	if err != nil || !strings.Contains(out, `"provider": "open-meteo"`) || !strings.Contains(out, `"weighted_ratio"`) || strings.Contains(out, "provider_error") {
		t.Errorf("json: %q %v", out, err)
	}
}

func TestPerformanceDegradesWhenProviderIsDown(t *testing.T) {
	resetPerfFlags(t)
	perfEnv(t)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", http.StatusServiceUnavailable) }))
	defer down.Close()
	old := lib.OpenMeteoForecastURL
	lib.OpenMeteoForecastURL = down.URL
	defer func() { lib.OpenMeteoForecastURL = old }()

	out, err := runCmd(t, reportPerformanceCmd)
	if err != nil {
		t.Fatalf("provider outage must not fail the report: %v", err)
	}
	for _, want := range []string{"ACTUAL kWh", "20.0", "unavailable", "status 503"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "EXPECTED") {
		t.Error("no expected column when the provider is down")
	}
	outputFormat = outputJSON
	if out, _ := runCmd(t, reportPerformanceCmd); !strings.Contains(out, `"provider_error"`) {
		t.Errorf("json should carry provider_error: %s", out)
	}
}

func TestPerformanceUsesCacheOnSecondRun(t *testing.T) {
	resetPerfFlags(t)
	noCache = false
	configFile = t.TempDir() + "/config" // the cache lives beside the config file
	dates := perfEnv(t)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = fmt.Fprintf(w, `{"hourly":{"time":[%q,%q,%q],"global_tilted_irradiance":[2000,2000,100]}}`,
			dates[0]+"T12:00", dates[1]+"T12:00", dates[2]+"T12:00")
	}))
	defer srv.Close()
	old := lib.OpenMeteoForecastURL
	lib.OpenMeteoForecastURL = srv.URL
	defer func() { lib.OpenMeteoForecastURL = old }()
	for i := 0; i < 2; i++ {
		if _, err := runCmd(t, reportPerformanceCmd); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("provider calls = %d, want 1 (second run served from cache)", calls)
	}
}

func TestPerformanceErrors(t *testing.T) {
	tests := []struct {
		name string
		set  func()
		want string
	}{
		{"days low", func() { perfDays = 0 }, "--days"},
		{"days high", func() { perfDays = 91 }, "--days"},
		{"threshold", func() { perfThreshold = 2 }, "--threshold"},
		{"provider", func() { perfProvider = "nope" }, "unknown provider"},
		{"missing kw", func() { perfKWPeak = "" }, "kw_peak"},
		{"bad number", func() { perfLat = "north" }, "not a number"},
		{"bad tilt", func() { perfTilt = "120" }, "tilt"},
	}
	for _, tt := range tests {
		resetPerfFlags(t)
		perfEnv(t)
		tt.set()
		if _, err := runCmd(t, reportPerformanceCmd); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	// The site error tells the user how to fix it.
	resetPerfFlags(t)
	perfEnv(t)
	perfKWPeak = ""
	t.Setenv("ENPHASE_SITE_KW_PEAK", "")
	if _, err := runCmd(t, reportPerformanceCmd); err == nil || !strings.Contains(err.Error(), "ENPHASE_SITE_LAT") {
		t.Errorf("hint missing: %v", err)
	}
}

func TestPerfSitePrecedenceFlagConfigEnv(t *testing.T) {
	resetPerfFlags(t)
	orig := loadedConfig
	defer func() { loadedConfig = orig }()
	loadedConfig = &lib.Config{SiteLat: "10", SiteLon: "20", SiteKWPeak: "7", SiteTilt: "25"}
	t.Setenv("ENPHASE_SITE_AZIMUTH", "45")
	t.Setenv("ENPHASE_SITE_TILT", "99") // the config value wins over env
	perfLat, perfLon, perfKWPeak = "", "", ""
	perfLoss = ""
	site, err := perfSite()
	if err != nil {
		t.Fatal(err)
	}
	if site.Lat != 10 || site.Lon != 20 || site.KWPeak != 7 || site.Tilt != 25 || site.Azimuth != 45 {
		t.Errorf("site = %+v", site)
	}
	perfLat = "11" // a flag wins over config
	if site, _ = perfSite(); site.Lat != 11 {
		t.Errorf("flag should win: %+v", site)
	}
}
