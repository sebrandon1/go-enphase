package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
	"github.com/spf13/cobra"
)

var recordOut string

var envoyRecordCmd = &cobra.Command{
	Use:   cmdRecord,
	Short: "Capture scrubbed Envoy responses as mock fixtures",
	Long: `Fetch each endpoint the mock serves from a real Envoy and write the
response to --out with serial numbers, tokens, MAC and IP addresses scrubbed.
Review the output before committing it.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := getEnvoyClient()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(recordOut, 0o750); err != nil {
			return fmt.Errorf("error creating output directory: %w", err)
		}
		written, err := recordEnvoy(client, recordOut, os.Stderr)
		if err != nil {
			return err
		}
		fmt.Printf("Wrote %d fixture(s) to %s\n", written, recordOut)
		return nil
	},
}

// recordEnvoy captures every mock endpoint into dir, scrubbing as it goes.
// Endpoints the gateway does not serve (for example /ivp/meters on old
// firmware) are skipped with a warning. It fails if nothing was captured.
func recordEnvoy(client *lib.Client, dir string, warn *os.File) (int, error) {
	endpoints := mockenvoy.Endpoints()
	paths := make([]string, 0, len(endpoints))
	for p := range endpoints {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	scrubber := mockenvoy.NewScrubber()
	written := 0
	for _, path := range paths {
		raw, err := client.GetEnvoyRaw(path)
		if err != nil {
			fmt.Fprintf(warn, "Warning: skipping %s: %v\n", path, err)
			continue
		}
		name := endpoints[path]
		out, err := scrubFixture(scrubber, name, raw)
		if err != nil {
			return written, fmt.Errorf("error scrubbing %s: %w", path, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), out, 0o600); err != nil {
			return written, fmt.Errorf("error writing %s: %w", name, err)
		}
		written++
	}
	if written == 0 {
		return 0, fmt.Errorf("no endpoints could be recorded")
	}
	return written, nil
}

func scrubFixture(s *mockenvoy.Scrubber, name string, raw []byte) ([]byte, error) {
	if strings.HasSuffix(name, ".xml") {
		return s.ScrubXML(raw), nil
	}
	return s.ScrubJSON(raw)
}

func init() {
	envoyRecordCmd.Flags().StringVar(&recordOut, "out", "testdata", "Directory to write scrubbed fixtures to")
	envoyCmd.AddCommand(envoyRecordCmd)
}
