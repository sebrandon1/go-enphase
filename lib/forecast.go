package lib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Provider base URLs; tests point them at httptest servers.
var (
	OpenMeteoForecastURL = "https://api.open-meteo.com/v1/forecast"
	OpenMeteoArchiveURL  = "https://archive-api.open-meteo.com/v1/archive"
	ForecastSolarURL     = "https://api.forecast.solar"
)

const (
	// DefaultLossFactor is the share of irradiance-based output lost to wiring,
	// soiling, temperature and inverter efficiency (the PVWatts default).
	DefaultLossFactor = 0.14
	// openMeteoRecentDays is how far back the forecast endpoint serves modeled
	// data; older dates come from the archive.
	openMeteoRecentDays = 90
	maxProviderBody     = 8 << 20
	providerTimeout     = 15 * time.Second
)

// Site describes where and how the panels are installed. Tilt and azimuth are
// not in the Enphase API, so the user supplies them. Azimuth is 0 for south,
// -90 east, 90 west.
type Site struct {
	Lat        float64
	Lon        float64
	KWPeak     float64
	Tilt       float64
	Azimuth    float64
	LossFactor float64
}

// Validate checks the site values.
func (s Site) Validate() error {
	switch {
	case s.Lat < -90 || s.Lat > 90 || (s.Lat == 0 && s.Lon == 0):
		return errors.New("site latitude must be between -90 and 90 (and set together with longitude)")
	case s.Lon < -180 || s.Lon > 180:
		return errors.New("site longitude must be between -180 and 180")
	case s.KWPeak <= 0:
		return errors.New("site kw_peak (panel capacity in kW) must be above 0")
	case s.Tilt < 0 || s.Tilt > 90:
		return errors.New("site tilt must be between 0 and 90 degrees")
	case s.Azimuth < -180 || s.Azimuth > 180:
		return errors.New("site azimuth must be between -180 and 180 degrees (0 = south)")
	case s.LossFactor < 0 || s.LossFactor >= 1:
		return errors.New("site loss factor must be from 0 up to (not including) 1")
	}
	return nil
}

// RoundedCoords rounds the coordinates to 2 decimals (about 1 km) before they
// leave the machine. This is the only location data sent to providers.
func (s Site) RoundedCoords() (lat, lon float64) {
	return math.Round(s.Lat*100) / 100, math.Round(s.Lon*100) / 100
}

// CacheKey identifies the site parameters that affect expected output.
func (s Site) CacheKey() string {
	lat, lon := s.RoundedCoords()
	return fmt.Sprintf("%.2f,%.2f,%.0f,%.0f,%.3f,%.3f", lat, lon, s.Tilt, s.Azimuth, s.KWPeak, s.LossFactor)
}

// ParseSite builds a Site from config-style strings. Empty tilt, azimuth and
// loss fall back to 30 degrees, south and DefaultLossFactor.
func ParseSite(lat, lon, kwPeak, tilt, azimuth, loss string) (Site, error) {
	s := Site{Tilt: 30, LossFactor: DefaultLossFactor}
	for _, f := range []struct {
		name string
		in   string
		dst  *float64
	}{{"latitude", lat, &s.Lat}, {"longitude", lon, &s.Lon}, {"kw_peak", kwPeak, &s.KWPeak},
		{"tilt", tilt, &s.Tilt}, {"azimuth", azimuth, &s.Azimuth}, {"loss", loss, &s.LossFactor}} {
		if strings.TrimSpace(f.in) == "" {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(f.in), 64)
		if err != nil {
			return Site{}, fmt.Errorf("site %s %q is not a number", f.name, f.in)
		}
		*f.dst = v
	}
	return s, s.Validate()
}

// Provider estimates the energy a site should produce each day.
type Provider interface {
	Name() string
	// DailyExpectedWh returns expected Wh keyed by YYYY-MM-DD (the site's
	// local day). Days the provider cannot cover are omitted.
	DailyExpectedWh(ctx context.Context, site Site, from, to time.Time) (map[string]float64, error)
}

func providerClient(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: providerTimeout}
}

func getJSON(ctx context.Context, c *http.Client, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := providerClient(c).Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", scrubURLError(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("parsing response: %w", err)
	}
	return nil
}

// scrubURLError drops the request URL from transport errors.
func scrubURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// OpenMeteo derives expected output from modeled hourly irradiance on the
// panel plane (global_tilted_irradiance). It needs no key and, unlike a pure
// forecast, covers past days, so it can be compared with actual production.
type OpenMeteo struct {
	HTTP *http.Client
	Now  func() time.Time
}

// Name implements Provider.
func (OpenMeteo) Name() string { return "open-meteo" }

type openMeteoResponse struct {
	Hourly struct {
		Time []string   `json:"time"`
		GTI  []*float64 `json:"global_tilted_irradiance"`
	} `json:"hourly"`
}

// DailyExpectedWh sums each local day's hourly irradiance (W/m2, one-hour
// means) times kWp times (1 - loss), which gives Wh because 1 kW/m2 on a
// 1 kWp array yields 1 kW.
func (o OpenMeteo) DailyExpectedWh(ctx context.Context, site Site, from, to time.Time) (map[string]float64, error) {
	if err := site.Validate(); err != nil {
		return nil, err
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	base := OpenMeteoForecastURL
	if from.Before(now.AddDate(0, 0, -openMeteoRecentDays)) {
		base = OpenMeteoArchiveURL
	}
	lat, lon := site.RoundedCoords()
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(lat, 'f', 2, 64))
	q.Set("longitude", strconv.FormatFloat(lon, 'f', 2, 64))
	q.Set("hourly", "global_tilted_irradiance")
	q.Set("tilt", strconv.FormatFloat(site.Tilt, 'f', -1, 64))
	q.Set("azimuth", strconv.FormatFloat(site.Azimuth, 'f', -1, 64))
	q.Set("start_date", from.Format("2006-01-02"))
	q.Set("end_date", to.Format("2006-01-02"))
	q.Set("timezone", "auto")

	var r openMeteoResponse
	if err := getJSON(ctx, o.HTTP, base+"?"+q.Encode(), &r); err != nil {
		return nil, fmt.Errorf("open-meteo: %w", err)
	}
	if len(r.Hourly.Time) != len(r.Hourly.GTI) {
		return nil, errors.New("open-meteo: hourly time and irradiance lengths differ")
	}
	out := map[string]float64{}
	for i, ts := range r.Hourly.Time {
		if len(ts) < 10 || r.Hourly.GTI[i] == nil {
			continue
		}
		out[ts[:10]] += *r.Hourly.GTI[i] * site.KWPeak * (1 - site.LossFactor)
	}
	return out, nil
}

// ForecastSolar uses the forecast.solar estimate API. It only forecasts today
// and later (and its free tier is rate limited), so it cannot score past days;
// it is useful for "what to expect" and for tracking forecast error over time.
type ForecastSolar struct {
	HTTP *http.Client
}

// Name implements Provider.
func (ForecastSolar) Name() string { return "forecast-solar" }

type forecastSolarResponse struct {
	Result map[string]float64 `json:"result"`
}

// DailyExpectedWh implements Provider. Values are used as forecast.solar
// returns them; its own model decides losses, so the site loss factor is not
// applied.
func (f ForecastSolar) DailyExpectedWh(ctx context.Context, site Site, from, to time.Time) (map[string]float64, error) {
	if err := site.Validate(); err != nil {
		return nil, err
	}
	lat, lon := site.RoundedCoords()
	u := fmt.Sprintf("%s/estimate/watthours/day/%.2f/%.2f/%.0f/%.0f/%.3f",
		ForecastSolarURL, lat, lon, site.Tilt, site.Azimuth, site.KWPeak)
	var r forecastSolarResponse
	if err := getJSON(ctx, f.HTTP, u, &r); err != nil {
		return nil, fmt.Errorf("forecast.solar: %w", err)
	}
	lo, hi := from.Format("2006-01-02"), to.Format("2006-01-02")
	out := map[string]float64{}
	for d, wh := range r.Result {
		if d >= lo && d <= hi {
			out[d] = wh
		}
	}
	return out, nil
}

// NewProvider returns the named provider.
func NewProvider(name string) (Provider, error) {
	switch name {
	case "", "open-meteo":
		return OpenMeteo{}, nil
	case "forecast-solar":
		return ForecastSolar{}, nil
	}
	return nil, fmt.Errorf("unknown provider %q (want open-meteo or forecast-solar)", name)
}
