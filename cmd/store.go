package cmd

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/store"
	"github.com/spf13/cobra"
)

var (
	storePathFlag string
	fromStore     bool
	syncSince     string
	syncDryRun    bool
	syncInverters bool

	openStores   = map[string]*store.Store{}
	openStoresMu sync.Mutex
)

// storePath resolves the database location: --db, else data.db beside the config file.
func storePath() string {
	if storePathFlag != "" {
		return storePathFlag
	}
	return filepath.Join(configDir(), "data.db")
}

// configDir is the directory holding the config file.
func configDir() string {
	path := configFile
	if path == "" {
		path = lib.DefaultConfigPath()
	}
	return filepath.Dir(path)
}

// openStore opens the local store once per process.
func openStore() (*store.Store, error) {
	openStoresMu.Lock()
	defer openStoresMu.Unlock()
	path := storePath()
	if s, ok := openStores[path]; ok {
		return s, nil
	}
	s, err := store.Open(path)
	if err != nil {
		return nil, fmt.Errorf("error opening store: %w", err)
	}
	openStores[path] = s
	return s, nil
}

// closeStores closes every store opened during the command.
func closeStores() {
	openStoresMu.Lock()
	defer openStoresMu.Unlock()
	for p, s := range openStores {
		_ = s.Close()
		delete(openStores, p)
	}
}

// systemIDFromStore picks the stored system when --system-id is omitted, so
// store-backed reports need no network at all.
func systemIDFromStore() error {
	s, err := openStore()
	if err != nil {
		return err
	}
	ids, err := s.SystemIDs(context.Background())
	if err != nil {
		return fmt.Errorf("error reading store: %w", err)
	}
	switch len(ids) {
	case 1:
		systemID = strconv.Itoa(ids[0])
		return nil
	case 0:
		return fmt.Errorf("the local store is empty; run: go-enphase sync")
	}
	return fmt.Errorf("the local store has %d systems; pass --system-id", len(ids))
}

// reportEnergy returns production data from the store when --from-store is
// set, otherwise from the cloud API.
func reportEnergy(client *lib.Client, sysID, start, end string) (*lib.EnergyLifetime, error) {
	if !fromStore {
		return client.GetEnergyLifetime(sysID, start, end)
	}
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	id, err := strconv.Atoi(sysID)
	if err != nil {
		return nil, fmt.Errorf("invalid system ID %q", sysID)
	}
	return s.EnergyLifetime(context.Background(), id, start, end)
}

// reportConsumption is the consumption counterpart of reportEnergy.
func reportConsumption(client *lib.Client, sysID, start, end string) (*lib.ConsumptionLifetime, error) {
	if !fromStore {
		return client.GetConsumptionLifetime(sysID, start, end)
	}
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	id, err := strconv.Atoi(sysID)
	if err != nil {
		return nil, fmt.Errorf("invalid system ID %q", sysID)
	}
	return s.ConsumptionLifetime(context.Background(), id, start, end)
}

var syncCmd = &cobra.Command{
	Use:   cmdSync,
	Short: "Backfill daily history from the cloud into the local store",
	Long: `Fetch daily production and consumption into the local SQLite store
(default ~/.enphase/data.db). Only days after the last sync are fetched, so
re-running costs nothing once up to date (use --since to refetch a range).
--dry-run prints the range and API call count without calling. --inverters also
records a per-inverter snapshot from the local Envoy.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		defer closeStores()
		if err := requireSystemIDNetwork(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		s, err := openStore()
		if err != nil {
			return err
		}
		res, err := store.Sync(context.Background(), client, s, systemID, store.SyncOptions{
			Since: syncSince, DryRun: syncDryRun, Now: reportNow(),
		})
		if err != nil {
			return fmt.Errorf("error syncing: %w", err)
		}
		if syncInverters && !syncDryRun {
			if err := snapshotInverters(context.Background(), s); err != nil {
				return err
			}
		}
		if isJSONOutput() {
			printJSON(res)
			return nil
		}
		fmt.Print(formatSyncResult(res, syncDryRun))
		return nil
	},
}

// requireSystemIDNetwork resolves the system ID from the API (never the store).
func requireSystemIDNetwork() error {
	saved := fromStore
	fromStore = false
	defer func() { fromStore = saved }()
	return requireSystemID()
}

func snapshotInverters(ctx context.Context, s *store.Store) error {
	envoy, err := getEnvoyClient()
	if err != nil {
		return err
	}
	readings, err := envoy.GetInverterReadingsCtx(ctx)
	if err != nil {
		return fmt.Errorf("error reading inverters for snapshot: %w", err)
	}
	return s.RecordInverters(ctx, reportNow(), readings)
}

func formatSyncResult(r *store.SyncResult, dry bool) string {
	if len(r.Ranges) == 0 {
		return "Store is up to date; no API calls made.\n"
	}
	verb := "Synced"
	if dry {
		verb = "Would sync"
	}
	rg := r.Ranges[0]
	start := rg.Start
	if start == "" {
		start = "the beginning of history"
	}
	out := fmt.Sprintf("%s %s through %s: %d API call(s)", verb, start, rg.End, r.APICalls)
	if !dry {
		out += fmt.Sprintf(", %d day(s) written", r.RowsWritten)
	}
	out += "\n"
	for _, w := range r.Warnings {
		out += "Warning: " + w + "\n"
	}
	return out
}

var storeCmd = &cobra.Command{
	Use:   cmdStore,
	Short: "Inspect and maintain the local store",
}

var storeStatsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show row counts and date coverage",
	RunE: func(cmd *cobra.Command, args []string) error {
		defer closeStores()
		s, err := openStore()
		if err != nil {
			return err
		}
		st, err := s.Stats(context.Background())
		if err != nil {
			return fmt.Errorf("error reading stats: %w", err)
		}
		if isJSONOutput() {
			printJSON(st)
			return nil
		}
		fmt.Print(formatStoreStats(st))
		return nil
	},
}

var storeVacuumCmd = &cobra.Command{
	Use:   "vacuum",
	Short: "Compact the database file",
	RunE: func(cmd *cobra.Command, args []string) error {
		defer closeStores()
		s, err := openStore()
		if err != nil {
			return err
		}
		if err := s.Vacuum(context.Background()); err != nil {
			return err
		}
		fmt.Println("Store compacted.")
		return nil
	},
}

func formatStoreStats(st *store.Stats) string {
	out := fmt.Sprintf("=== Local Store ===\n\n  Path:               %s\n  Schema version:     %d\n  Size:               %.1f KiB\n  Systems:            %d\n  Daily rows:         %d\n",
		st.Path, st.SchemaVersion, float64(st.SizeBytes)/1024, st.Systems, st.DailyRows)
	if st.DailyRows > 0 {
		out += fmt.Sprintf("  Coverage:           %s to %s\n", st.FirstDate, st.LastDate)
	}
	out += fmt.Sprintf("  Interval rows:      %d\n  Inverter snapshots: %d\n", st.IntervalRows, st.InverterSnapshots)
	return out
}

func init() {
	syncCmd.Flags().StringVar(&syncSince, "since", "", "Fetch from this date (YYYY-MM-DD) instead of resuming from the last sync")
	syncCmd.Flags().BoolVar(&syncDryRun, "dry-run", false, "Print the range and API call count without calling the API")
	syncCmd.Flags().BoolVar(&syncInverters, "inverters", false, "Also snapshot per-inverter output from the local Envoy")
	storeCmd.AddCommand(storeStatsCmd)
	storeCmd.AddCommand(storeVacuumCmd)
	rootCmd.AddCommand(syncCmd)
	rootCmd.AddCommand(storeCmd)
}
