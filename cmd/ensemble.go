package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

const (
	cmdBatteryLocal = "battery"
	cmdGrid         = "grid"
)

// optional runs a fetch whose endpoint may not exist on this gateway. An
// unsupported endpoint yields (nil, nil) and a note on stderr; other errors fail.
func optional[T any](name string, fetch func() (*T, error)) (*T, error) {
	v, err := fetch()
	if err == nil {
		return v, nil
	}
	if errors.Is(err, lib.ErrUnsupportedFirmware) {
		fmt.Fprintf(os.Stderr, "Note: %s is not available on this gateway\n", name)
		return nil, nil
	}
	return nil, fmt.Errorf("error getting %s: %w", name, err)
}

var envoyBatteryCmd = &cobra.Command{
	Use:   cmdBatteryLocal,
	Short: "Get local battery inventory, power and state of charge",
	Long:  "Reads /ivp/ensemble/inventory, /power and /secctrl. Read-only. Reports a clean message when the gateway has no battery system or its firmware lacks these endpoints.",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := getEnvoyClient()
		if err != nil {
			return err
		}
		inv, err := client.GetEnsembleInventory()
		if err != nil {
			if errors.Is(err, lib.ErrUnsupportedFirmware) {
				return fmt.Errorf("battery data is not available on this gateway (no Ensemble battery system or older firmware)")
			}
			return fmt.Errorf("error getting battery inventory: %w", err)
		}
		power, err := optional("battery power", client.GetEnsemblePower)
		if err != nil {
			return err
		}
		sec, err := optional("battery aggregate state", client.GetEnsembleSecCtrl)
		if err != nil {
			return err
		}
		if isJSONOutput() {
			printJSON(map[string]any{"inventory": inv, "power": power, "secctrl": sec})
			return nil
		}
		fmt.Print(lib.FormatBattery(inv, power, sec))
		return nil
	},
}

var envoyGridCmd = &cobra.Command{
	Use:   cmdGrid,
	Short: "Get grid state: grid-tied or islanded, relay state, live flows",
	Long:  "Reads /ivp/ensemble/relay, /ivp/livedata/status and the storage settings from /admin/lib/tariff (which can need an installer-level token). Read-only.",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := getEnvoyClient()
		if err != nil {
			return err
		}
		relay, err := optional("grid relay", client.GetEnsembleRelay)
		if err != nil {
			return err
		}
		live, err := optional("live data", client.GetLiveDataStatus)
		if err != nil {
			return err
		}
		if relay == nil && live == nil {
			return fmt.Errorf("grid state is not available on this gateway")
		}
		settings, serr := optional("storage settings", client.GetStorageSettings)
		if serr != nil { // often an auth failure; the rest is still useful
			fmt.Fprintf(os.Stderr, "Warning: %v\n", serr)
			settings = nil
		}
		status := lib.DeriveGridStatus(relay, live)
		if isJSONOutput() {
			printJSON(map[string]any{"grid": status, "relay": relay, "live": live, "storage_settings": settings})
			return nil
		}
		fmt.Print(lib.FormatGrid(status, relay, live, settings))
		return nil
	},
}

func init() {
	envoyCmd.AddCommand(envoyBatteryCmd)
	envoyCmd.AddCommand(envoyGridCmd)
}
