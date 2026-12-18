package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
	"github.com/spf13/cobra"
)

var (
	mockPort     int
	mockFirmware string
	mockInterval time.Duration
)

var mockCmd = &cobra.Command{
	Use:   cmdMock,
	Short: "Run a fake local Envoy for development and testing (Ctrl+C to stop)",
	Long: `Serve fixture data over TLS, imitating a local Envoy gateway, so every
envoy subcommand can be tried without hardware. Point the CLI at the printed
host with --envoy-ip and --envoy-token.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		fw, err := mockenvoy.ParseFirmware(mockFirmware)
		if err != nil {
			return err
		}
		srv, err := mockenvoy.Listen(
			mockenvoy.WithFirmware(fw),
			mockenvoy.WithPort(mockPort),
			mockenvoy.WithStreamInterval(mockInterval),
		)
		if err != nil {
			return fmt.Errorf("error starting mock envoy: %w", err)
		}
		defer srv.Close()

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return runMock(ctx, srv, fw)
	},
}

// runMock prints connection details and blocks until ctx is canceled.
func runMock(ctx context.Context, srv *mockenvoy.Server, fw mockenvoy.Firmware) error {
	fmt.Printf("Mock Envoy (%s firmware) listening on %s\n", fw, srv.URL)
	fmt.Printf("  --envoy-ip    %s\n", srv.Host())
	fmt.Printf("  --envoy-token %s\n", mockenvoy.ThrowawayJWT())
	fmt.Println("Press Ctrl+C to stop.")
	<-ctx.Done()
	return nil
}

func init() {
	mockCmd.Flags().IntVar(&mockPort, "port", 0, "Port to listen on (default: random free port)")
	mockCmd.Flags().StringVar(&mockFirmware, "firmware", string(mockenvoy.Metered), "Fixture set: metered, non-metered or no-meters")
	mockCmd.Flags().DurationVar(&mockInterval, "stream-interval", mockenvoy.DefaultStreamInterval, "Interval between SSE meter events")
	rootCmd.AddCommand(mockCmd)
}
