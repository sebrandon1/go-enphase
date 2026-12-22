package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	discoverTimeout time.Duration
	discoverSave    bool
)

var envoyDiscoverCmd = &cobra.Command{
	Use:   cmdDiscover,
	Short: "Find Envoy gateways on the local network",
	Long: `Browse mDNS (_enphase-envoy._tcp, IPv4 only) and, if that finds nothing,
scan the local /24 for gateways answering /info. Use --save to write the
address and serial into the config file when exactly one Envoy is found.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		found, err := lib.Discover(ctx, discoverTimeout)
		if err != nil {
			return fmt.Errorf("error discovering envoys: %w", err)
		}
		if isJSONOutput() {
			printJSON(found)
		} else {
			fmt.Print(formatDiscovered(found))
		}
		if discoverSave {
			return saveDiscovered(found)
		}
		return nil
	},
}

func formatDiscovered(found []lib.EnvoyInfo) string {
	if len(found) == 0 {
		return "No Envoy found. Check that you are on the same network, or pass --envoy-ip directly.\n"
	}
	out := fmt.Sprintf("=== Envoys (%d) ===\n\n", len(found))
	for _, e := range found {
		out += fmt.Sprintf("  %-16s serial %-14s firmware %s\n", e.Address, e.Serial, e.Software)
	}
	return out
}

// saveDiscovered writes the single discovered Envoy into the config file.
func saveDiscovered(found []lib.EnvoyInfo) error {
	if len(found) != 1 {
		return fmt.Errorf("--save needs exactly one Envoy, found %d; pick one and set ENPHASE_ENVOY_IP manually", len(found))
	}
	cfg := loadedConfig
	if cfg == nil {
		cfg = &lib.Config{Path: configFile}
	}
	if err := cfg.SaveEnvoy(found[0].Address, found[0].Serial); err != nil {
		return fmt.Errorf("error saving config: %w", err)
	}
	fmt.Fprintf(os.Stderr, "Saved ENPHASE_ENVOY_IP and ENPHASE_ENVOY_SERIAL to %s\n", configPathForDisplay())
	return nil
}

var envoyProbeCmd = &cobra.Command{
	Use:   cmdProbe,
	Short: "Report which Envoy endpoints work on this firmware",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := getEnvoyClient()
		if err != nil {
			return err
		}
		report, err := client.Probe(context.Background())
		if err != nil {
			return fmt.Errorf("error probing envoy: %w", err)
		}
		if isJSONOutput() {
			printJSON(report)
			return nil
		}
		fmt.Print(lib.FormatProbeReport(report))
		return nil
	},
}

func configPathForDisplay() string {
	if configFile != "" {
		return configFile
	}
	return lib.DefaultConfigPath()
}

func init() {
	envoyDiscoverCmd.Flags().DurationVar(&discoverTimeout, "timeout", lib.DefaultDiscoverTimeout, "How long to browse mDNS before scanning")
	envoyDiscoverCmd.Flags().BoolVar(&discoverSave, "save", false, "Save the found Envoy's IP and serial to the config file")
	envoyCmd.AddCommand(envoyDiscoverCmd)
	envoyCmd.AddCommand(envoyProbeCmd)
}
