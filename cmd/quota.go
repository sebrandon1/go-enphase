package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/sebrandon1/go-enphase/lib"
)

const (
	envMonthlyQuota = "ENPHASE_MONTHLY_QUOTA"
	quotaFileName   = "quota.json"
	cacheDirName    = "cache/telemetry"
)

// stateDir is the directory holding quota and cache state: next to the config file.
func stateDir() string {
	path := configFile
	if path == "" {
		path = lib.DefaultConfigPath()
	}
	if path == "" {
		return os.TempDir()
	}
	return filepath.Dir(path)
}

// monthlyQuota reads ENPHASE_MONTHLY_QUOTA, falling back to the default for
// unset or invalid values.
func monthlyQuota() int {
	if n, err := strconv.Atoi(os.Getenv(envMonthlyQuota)); err == nil && n > 0 {
		return n
	}
	return lib.DefaultMonthlyQuota
}

func newQuotaTracker() *lib.QuotaTracker {
	q := lib.NewQuotaTracker(filepath.Join(stateDir(), quotaFileName), monthlyQuota())
	q.Ignore = ignoreQuota
	return q
}

// applyCloudOptions wires quota tracking, response caching and dry-run into a cloud client.
func applyCloudOptions(c *lib.Client) {
	opts := []lib.ClientOption{lib.WithQuotaTracker(newQuotaTracker())}
	if !noCache {
		opts = append(opts, lib.WithCache(filepath.Join(stateDir(), cacheDirName), lib.DefaultTelemetryCacheTTL))
	}
	if dryRunRec != nil {
		opts = append(opts, lib.WithDryRun(dryRunRec))
	}
	for _, o := range opts {
		o(c)
	}
}

var realStdout *os.File

// startDryRun silences command output (zero-value data is meaningless) and
// records calls when --dry-run is set.
func startDryRun() {
	if !dryRun || dryRunRec != nil {
		return
	}
	dryRunRec = &lib.DryRun{}
	realStdout = os.Stdout
	if null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
		os.Stdout = null
	}
}

// finishDryRun prints the recorded calls and returns runErr. In dry-run mode an
// error after at least one recorded call is expected (commands run on empty
// data) and is reported as a note rather than a failure.
func finishDryRun(w io.Writer, runErr error) error {
	if dryRunRec == nil {
		return runErr
	}
	if realStdout != nil {
		os.Stdout = realStdout
	}
	eps := dryRunRec.Endpoints()
	if runErr != nil && len(eps) == 0 {
		return runErr
	}
	fmt.Fprintf(w, "Dry run: %d cloud API call(s), no requests sent\n", len(eps))
	for _, e := range eps {
		fmt.Fprintf(w, "  GET %s\n", e)
	}
	if runErr != nil {
		fmt.Fprintf(w, "Note: the command stopped early on empty dry-run data (%v); the real count may be higher.\n", runErr)
	}
	return nil
}
