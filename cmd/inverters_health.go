package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	healthDays      int
	healthThreshold float64
	healthSamples   string
	healthLayout    string
	healthSVG       string
)

const maxHealthDays = 90

var envoyInvertersHealthCmd = &cobra.Command{
	Use:   cmdHealth,
	Short: "Flag dead, underperforming, shaded or erratic panels",
	Long: `Compare each microinverter to the fleet median at the same moment, so clouds and
dawn/dusk affect every panel equally and are not flagged. Reads the inverter snapshots in
the local store (record them with 'sync --inverters', for example from cron) or a JSON
file of samples ([{"ts":"2026-06-01T12:00:00Z","serial":"SN1","watts":240}, ...]).

--layout takes a CSV with columns serial,row,col (zero-based) and draws a shaded grid;
--svg writes the same grid as an SVG file.`,
	RunE: runInvertersHealth,
}

func runInvertersHealth(cmd *cobra.Command, args []string) error {
	cfg, err := healthConfigFromFlags()
	if err != nil {
		return err
	}
	samples, err := loadHealthSamples(cfg)
	if err != nil {
		return err
	}
	stats, findings := lib.AnalyzePanels(samples, cfg)

	var layout lib.Layout
	if healthLayout != "" {
		if layout, err = loadHealthLayout(stats); err != nil {
			return err
		}
	}
	if healthSVG != "" {
		if err := os.WriteFile(healthSVG, []byte(lib.RenderHeatmapSVG(layout, stats)), 0o644); err != nil {
			return fmt.Errorf("error writing SVG: %w", err)
		}
	}
	if isJSONOutput() {
		printJSON(map[string]any{"stats": stats, "findings": findings})
		return nil
	}
	fmt.Print(lib.FormatPanelHealth(stats, findings, cfg))
	if layout != nil {
		fmt.Println()
		fmt.Print(lib.RenderHeatmapText(layout, stats))
		if missing := layout.Unplaced(stats); len(missing) > 0 {
			fmt.Printf("Not in the layout file: %v\n", missing)
		}
	}
	if healthSVG != "" {
		fmt.Printf("Wrote %s\n", healthSVG)
	}
	return nil
}

func healthConfigFromFlags() (lib.HealthConfig, error) {
	if healthDays < 1 || healthDays > maxHealthDays {
		return lib.HealthConfig{}, fmt.Errorf("--days must be between 1 and %d, got %d", maxHealthDays, healthDays)
	}
	if healthThreshold <= 0 || healthThreshold > 1 {
		return lib.HealthConfig{}, fmt.Errorf("--threshold must be above 0 and at most 1, got %v", healthThreshold)
	}
	if healthSVG != "" && healthLayout == "" {
		return lib.HealthConfig{}, fmt.Errorf("--svg needs --layout")
	}
	cfg := lib.DefaultHealthConfig()
	cfg.WindowDays = healthDays
	cfg.Threshold = healthThreshold
	cfg.Location = reportNow().Location()
	if cfg.MinDaysBelow > healthDays {
		cfg.MinDaysBelow = healthDays
	}
	if cfg.ShadeMinDays > healthDays {
		cfg.ShadeMinDays = healthDays
	}
	return cfg, nil
}

func loadHealthSamples(cfg lib.HealthConfig) ([]lib.InverterSample, error) {
	if healthSamples != "" {
		data, err := os.ReadFile(healthSamples)
		if err != nil {
			return nil, fmt.Errorf("error reading samples file: %w", err)
		}
		var samples []lib.InverterSample
		if err := json.Unmarshal(data, &samples); err != nil {
			return nil, fmt.Errorf("error parsing samples file: %w", err)
		}
		return samples, nil
	}
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	since := reportNow().Add(-time.Duration(cfg.WindowDays+1) * 24 * time.Hour)
	samples, err := s.InverterSamples(context.Background(), since, time.Time{})
	if err != nil {
		return nil, fmt.Errorf("error reading inverter samples: %w", err)
	}
	return samples, nil
}

func loadHealthLayout(stats []lib.PanelStat) (lib.Layout, error) {
	f, err := os.Open(healthLayout)
	if err != nil {
		return nil, fmt.Errorf("error opening layout file: %w", err)
	}
	defer f.Close()
	known := make([]string, len(stats))
	for i, s := range stats {
		known[i] = s.Serial
	}
	return lib.ParseLayout(f, known)
}

func init() {
	envoyInvertersHealthCmd.Flags().IntVar(&healthDays, "days", 7, "Trailing days to analyze (1-90)")
	envoyInvertersHealthCmd.Flags().Float64Var(&healthThreshold, "threshold", 0.8, "Fraction of the fleet median below which a panel counts as low")
	envoyInvertersHealthCmd.Flags().StringVar(&healthSamples, "samples-file", "", "Analyze samples from a JSON file instead of the local store")
	envoyInvertersHealthCmd.Flags().StringVar(&healthLayout, "layout", "", "CSV of serial,row,col to draw a panel grid")
	envoyInvertersHealthCmd.Flags().StringVar(&healthSVG, "svg", "", "Write the layout grid as an SVG file (needs --layout)")
	envoyInvertersCmd.AddCommand(envoyInvertersHealthCmd)
}
