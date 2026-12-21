package cmd

import (
	"context"
	"fmt"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   cmdDoctor,
	Short: "Check credentials, Envoy reachability, tokens and firmware",
	Long: `Run one-shot diagnostics. Each check prints PASS, WARN or FAIL with a
one-line fix. Secrets are never printed. Exits non-zero if any check fails.`,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		in := lib.DoctorInput{
			ConfigPath:   configPathForDisplay(),
			APIKey:       apiKey,
			AccessToken:  accessToken,
			RefreshToken: refreshToken,
			ClientID:     clientID,
			ClientSecret: clientSecret,
			EnvoyIP:      envoyIP,
			EnvoyToken:   envoyToken,
			EnvoySerial:  envoySerial,
		}
		if apiKey != "" {
			in.Quota = newQuotaTracker()
		}
		if envoyIP != "" {
			c, err := getEnvoyClient()
			if err != nil {
				return err
			}
			in.Envoy = c
		}
		checks := lib.RunDoctor(context.Background(), in)
		if isJSONOutput() {
			printJSON(checks)
		} else {
			fmt.Print(lib.FormatChecks(checks))
		}
		if lib.HasFailure(checks) {
			return fmt.Errorf("doctor found failures")
		}
		return nil
	},
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}
