package cmd

import (
	"fmt"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	evSerial    string
	evStartDate string
	evEndDate   string
	evLimit     int
)

var evCmd = &cobra.Command{
	Use:   "ev",
	Short: "IQ EV charger data from the cloud (read-only)",
}

// evClient returns the cloud client and the charger serial to use: --serial, or
// the only charger on the system.
func evClient() (*lib.Client, string, error) {
	if err := requireSystemID(); err != nil {
		return nil, "", err
	}
	client, err := getCloudClient()
	if err != nil {
		return nil, "", err
	}
	if evSerial != "" {
		return client, evSerial, nil
	}
	chargers, err := client.ListEVChargers(systemID)
	if err != nil {
		return nil, "", fmt.Errorf("error listing EV chargers: %w", err)
	}
	switch len(chargers) {
	case 0:
		return nil, "", fmt.Errorf("no EV chargers on system %s", systemID)
	case 1:
		return client, chargers[0].SerialNumber, nil
	}
	return nil, "", fmt.Errorf("system %s has %d EV chargers; pass --serial (see 'get ev devices')", systemID, len(chargers))
}

var evDevicesCmd = &cobra.Command{
	Use:   "devices",
	Short: "List EV chargers",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireSystemID(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		chargers, err := client.ListEVChargers(systemID)
		if err != nil {
			return fmt.Errorf("error listing EV chargers: %w", err)
		}
		if isJSONOutput() {
			printJSON(chargers)
			return nil
		}
		fmt.Print(lib.FormatEVChargers(chargers))
		return nil
	},
}

var evSessionsCmd = &cobra.Command{
	Use:   "sessions",
	Short: "List charging sessions",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateDateFlag("start-date", evStartDate); err != nil {
			return err
		}
		if err := validateDateFlag("end-date", evEndDate); err != nil {
			return err
		}
		client, serial, err := evClient()
		if err != nil {
			return err
		}
		sessions, err := client.GetEVSessions(systemID, serial, lib.EVSessionOptions{StartDate: evStartDate, EndDate: evEndDate, Limit: evLimit})
		if err != nil {
			return fmt.Errorf("error getting EV sessions: %w", err)
		}
		if isJSONOutput() {
			printJSON(sessions)
			return nil
		}
		fmt.Print(lib.FormatEVSessions(sessions))
		return nil
	},
}

var evSchedulesCmd = &cobra.Command{
	Use:   "schedules",
	Short: "Show charging schedules",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, serial, err := evClient()
		if err != nil {
			return err
		}
		schedules, err := client.GetEVSchedules(systemID, serial)
		if err != nil {
			return fmt.Errorf("error getting EV schedules: %w", err)
		}
		if isJSONOutput() {
			printJSON(schedules)
			return nil
		}
		fmt.Print(lib.FormatEVSchedules(schedules))
		return nil
	},
}

var evLifetimeCmd = &cobra.Command{
	Use:   "lifetime",
	Short: "Daily EV charging energy (Wh)",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateDateFlag("start-date", evStartDate); err != nil {
			return err
		}
		if err := validateDateFlag("end-date", evEndDate); err != nil {
			return err
		}
		client, serial, err := evClient()
		if err != nil {
			return err
		}
		life, err := client.GetEVLifetime(systemID, serial, evStartDate, evEndDate)
		if err != nil {
			return fmt.Errorf("error getting EV lifetime energy: %w", err)
		}
		if isJSONOutput() {
			printJSON(life)
			return nil
		}
		fmt.Print(lib.FormatEVLifetime(life))
		return nil
	},
}

func init() {
	evCmd.PersistentFlags().StringVar(&evSerial, "serial", "", "Charger serial number (default: the only charger)")
	for _, c := range []*cobra.Command{evSessionsCmd, evLifetimeCmd} {
		c.Flags().StringVar(&evStartDate, "start-date", "", "Start date (YYYY-MM-DD)")
		c.Flags().StringVar(&evEndDate, "end-date", "", "End date (YYYY-MM-DD)")
	}
	evSessionsCmd.Flags().IntVar(&evLimit, "limit", 0, "Maximum sessions to return (default: API default)")
	evCmd.AddCommand(evDevicesCmd, evSessionsCmd, evSchedulesCmd, evLifetimeCmd)
	getCmd.AddCommand(evCmd)
}
