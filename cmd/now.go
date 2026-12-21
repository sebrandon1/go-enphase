package cmd

import (
	"fmt"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var nowCmd = &cobra.Command{
	Use:   cmdNow,
	Short: "Show current power flow with a single cloud API call",
	Long: `Fetch the latest telemetry for the system with one API call. Responses are
cached on disk for 60 seconds (use --no-cache to bypass), and every call counts
against the monthly quota (see auth status).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireSystemID(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		telemetry, err := client.GetLatestTelemetry(systemID)
		if err != nil {
			return fmt.Errorf("error getting latest telemetry: %w", err)
		}
		if isJSONOutput() {
			printJSON(telemetry)
			return nil
		}
		fmt.Print(lib.FormatLatestTelemetry(telemetry))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(nowCmd)
}
