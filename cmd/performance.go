package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	perfDays      int
	perfProvider  string
	perfThreshold float64
	perfMinWh     float64
	perfLat       string
	perfLon       string
	perfKWPeak    string
	perfTilt      string
	perfAzimuth   string
	perfLoss      string
)

const maxPerfDays = 90

var reportPerformanceCmd = &cobra.Command{
	Use:   "performance",
	Short: "Compare daily production with expected output from weather data",
	Long: `Compares each complete day's production with what the weather should have
produced, to separate "it was cloudy" from "my system is degrading".

Expected output comes from Open-Meteo (default, no key, covers past days) or
forecast.solar (forecasts only, so it cannot score past days). It needs your
panel capacity and location: --kw-peak, --lat, --lon, plus --tilt (default 30)
and --azimuth (default 0 = south, -90 east, 90 west), or the config/env keys
ENPHASE_SITE_LAT, _LON, _KW_PEAK, _TILT, _AZIMUTH and _LOSS.

Privacy: only the latitude and longitude rounded to 2 decimals (about 1 km),
the tilt, azimuth and capacity are sent to the provider. No serials, system
IDs or tokens are. If the provider is down, the actual-production columns are
still printed.`,
	RunE: runPerformance,
}

func runPerformance(cmd *cobra.Command, args []string) error {
	if perfDays < 1 || perfDays > maxPerfDays {
		return fmt.Errorf("--days must be between 1 and %d, got %d", maxPerfDays, perfDays)
	}
	if perfThreshold <= 0 || perfThreshold > 1 {
		return fmt.Errorf("--threshold must be above 0 and at most 1, got %v", perfThreshold)
	}
	provider, err := lib.NewProvider(perfProvider)
	if err != nil {
		return err
	}
	site, err := perfSite()
	if err != nil {
		return err
	}
	if err := requireSystemID(); err != nil {
		return err
	}
	var client *lib.Client
	if !fromStore {
		if client, err = getCloudClient(); err != nil {
			return err
		}
	}
	yesterday := reportNow().AddDate(0, 0, -1)
	start := yesterday.AddDate(0, 0, -(perfDays - 1))
	prod, err := reportEnergy(client, systemID, start.Format("2006-01-02"), yesterday.Format("2006-01-02"))
	if err != nil {
		return fmt.Errorf("error getting production: %w", err)
	}
	rows := lib.BuildDailyRows(prod, nil, perfDays)

	expected, provErr := expectedOutput(provider, site, start, yesterday)
	perf := lib.BuildPerformance(rows, expected, perfThreshold, perfMinWh)
	summary := lib.SummarizePerformance(perf)
	if isJSONOutput() {
		out := map[string]any{"provider": provider.Name(), "rows": perf, "summary": summary}
		if provErr != nil {
			out["provider_error"] = provErr.Error()
		}
		printJSON(out)
		return nil
	}
	fmt.Print(lib.FormatPerformance(perf, summary, provider.Name(), perfThreshold, provErr))
	return nil
}

func expectedOutput(p lib.Provider, site lib.Site, from, to time.Time) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if p.Name() == "open-meteo" && !noCache {
		p = lib.CachedProvider{Inner: p, Cache: lib.OpenForecastCache(filepath.Join(configDir(), "forecast-cache.json")), Now: reportNow}
	}
	return p.DailyExpectedWh(ctx, site, from, to)
}

// perfSite resolves the site from flags, then the config file, then the environment.
func perfSite() (lib.Site, error) {
	var cfg lib.Config
	if loadedConfig != nil {
		cfg = *loadedConfig
	}
	pick := func(flag, conf, env string) string {
		switch {
		case flag != "":
			return flag
		case conf != "":
			return conf
		}
		return os.Getenv(env)
	}
	site, err := lib.ParseSite(
		pick(perfLat, cfg.SiteLat, "ENPHASE_SITE_LAT"),
		pick(perfLon, cfg.SiteLon, "ENPHASE_SITE_LON"),
		pick(perfKWPeak, cfg.SiteKWPeak, "ENPHASE_SITE_KW_PEAK"),
		pick(perfTilt, cfg.SiteTilt, "ENPHASE_SITE_TILT"),
		pick(perfAzimuth, cfg.SiteAzimuth, "ENPHASE_SITE_AZIMUTH"),
		pick(perfLoss, cfg.SiteLoss, "ENPHASE_SITE_LOSS"))
	if err != nil {
		return site, fmt.Errorf("%w (set --lat, --lon and --kw-peak, or ENPHASE_SITE_LAT, ENPHASE_SITE_LON and ENPHASE_SITE_KW_PEAK)", err)
	}
	return site, nil
}

func init() {
	f := reportPerformanceCmd.Flags()
	f.IntVar(&perfDays, "days", 14, "Complete days to include (1-90)")
	f.StringVar(&perfProvider, "provider", "open-meteo", "Expected-output source: open-meteo or forecast-solar")
	f.Float64Var(&perfThreshold, "threshold", 0.75, "Flag days whose ratio is below this fraction of expected")
	f.Float64Var(&perfMinWh, "min-expected-wh", 2000, "Days with less expected output than this are marked low-forecast and not scored")
	f.StringVar(&perfLat, "lat", "", "Site latitude (sent to the provider rounded to 2 decimals)")
	f.StringVar(&perfLon, "lon", "", "Site longitude (sent to the provider rounded to 2 decimals)")
	f.StringVar(&perfKWPeak, "kw-peak", "", "Installed panel capacity in kW")
	f.StringVar(&perfTilt, "tilt", "", "Panel tilt in degrees from horizontal (default 30)")
	f.StringVar(&perfAzimuth, "azimuth", "", "Panel azimuth: 0 south, -90 east, 90 west (default 0)")
	f.StringVar(&perfLoss, "loss", "", "System loss factor 0-1 (default 0.14)")
	reportCmd.AddCommand(reportPerformanceCmd)
}
