package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockcloud"
	"github.com/sebrandon1/go-enphase/lib/store"
)

// useStore points the CLI at a temp store and restores globals afterwards.
func useStore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.db")
	origPath, origFrom, origSys, origFmt := storePathFlag, fromStore, systemID, outputFormat
	origSince, origDry, origInv := syncSince, syncDryRun, syncInverters
	storePathFlag = path
	t.Cleanup(func() {
		closeStores()
		storePathFlag, fromStore, systemID, outputFormat = origPath, origFrom, origSys, origFmt
		syncSince, syncDryRun, syncInverters = origSince, origDry, origInv
	})
	return path
}

// useMockCloud points cloudClient at the fixture cloud and returns the server.
func useMockCloud(t *testing.T) *mockcloud.Server {
	t.Helper()
	srv := mockcloud.NewServer()
	origURL, origClient := lib.CloudBaseURL, cloudClient
	lib.CloudBaseURL = srv.URL
	c, err := lib.NewClient("key", "token")
	if err != nil {
		t.Fatal(err)
	}
	cloudClient = c
	t.Cleanup(func() { lib.CloudBaseURL, cloudClient = origURL, origClient })
	return srv
}

func TestSyncThenReportFromStoreWorksOffline(t *testing.T) {
	useStore(t)
	srv := useMockCloud(t)
	systemID = mockcloud.SystemID

	out, err := runCmd(t, syncCmd)
	if err != nil || !strings.Contains(out, "Synced") || !strings.Contains(out, "day(s) written") {
		t.Fatalf("sync: out=%q err=%v", out, err)
	}

	// Cut the network: the cloud is gone and nothing may call it.
	srv.Close()
	lib.CloudBaseURL = "http://127.0.0.1:1"

	fromStore = true
	out, err = runCmd(t, reportMonthCmd, "2023-11")
	if err != nil {
		t.Fatalf("month --from-store offline: %v", err)
	}
	if !strings.Contains(out, "2023-11") {
		t.Errorf("month output missing the month:\n%s", out)
	}
}

func TestSyncSecondRunIsUpToDateAndStatsShowCoverage(t *testing.T) {
	useStore(t)
	useMockCloud(t)
	systemID = mockcloud.SystemID
	if _, err := runCmd(t, syncCmd); err != nil {
		t.Fatal(err)
	}
	// The fixture cloud ignores date params, so the second run refetches but writes nothing new.
	out, err := runCmd(t, syncCmd)
	if err != nil || !strings.Contains(out, "0 day(s) written") {
		t.Errorf("second sync: out=%q err=%v", out, err)
	}
	out, err = runCmd(t, storeStatsCmd)
	if err != nil || !strings.Contains(out, "Daily rows:         7") || !strings.Contains(out, "2023-11-01 to 2023-11-07") {
		t.Errorf("stats: out=%q err=%v", out, err)
	}
	outputFormat = outputJSON
	if out, err := runCmd(t, storeStatsCmd); err != nil || !strings.Contains(out, `"daily_rows": 7`) {
		t.Errorf("stats json: out=%q err=%v", out, err)
	}
	outputFormat = "text"
	if out, err := runCmd(t, storeVacuumCmd); err != nil || !strings.Contains(out, "compacted") {
		t.Errorf("vacuum: %q %v", out, err)
	}
}

func TestSyncDryRunPrintsPlanWithoutWriting(t *testing.T) {
	path := useStore(t)
	useMockCloud(t)
	systemID = mockcloud.SystemID
	syncDryRun = true
	out, err := runCmd(t, syncCmd)
	if err != nil || !strings.Contains(out, "Would sync") || !strings.Contains(out, "2 API call") {
		t.Errorf("out=%q err=%v", out, err)
	}
	closeStores()
	s, _ := store.Open(path)
	defer s.Close()
	if st, _ := s.Stats(t.Context()); st.DailyRows != 0 {
		t.Error("dry run wrote data")
	}
}

func TestSyncJSONOutput(t *testing.T) {
	useStore(t)
	useMockCloud(t)
	systemID = mockcloud.SystemID
	outputFormat = outputJSON
	out, err := runCmd(t, syncCmd)
	if err != nil || !strings.Contains(out, `"rows_written"`) {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestSyncPropagatesCloudErrors(t *testing.T) {
	useStore(t)
	useCloud(t, routes{}, 200) // every path 404s
	if _, err := runCmd(t, syncCmd); err == nil || !strings.Contains(err.Error(), "syncing") {
		t.Errorf("err = %v", err)
	}
}

func TestSystemIDFromStore(t *testing.T) {
	useStore(t)
	systemID = ""
	fromStore = true

	if err := requireSystemID(); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty store: %v", err)
	}

	s, _ := openStore()
	_ = s.UpsertDaily(t.Context(), 7, []lib.DailyRow{{Date: "2026-01-01"}})
	if err := requireSystemID(); err != nil || systemID != "7" {
		t.Errorf("one system: id=%q err=%v", systemID, err)
	}

	systemID = ""
	_ = s.UpsertDaily(t.Context(), 8, []lib.DailyRow{{Date: "2026-01-01"}})
	if err := requireSystemID(); err == nil || !strings.Contains(err.Error(), "--system-id") {
		t.Errorf("two systems: %v", err)
	}
}

func TestReportHelpersFallThroughToAPIWhenNotFromStore(t *testing.T) {
	useStore(t)
	useCloud(t, routes{
		"/api/v4/systems/123/energy_lifetime":      `{"start_date":"2026-01-01","system_id":123,"production":[1,2]}`,
		"/api/v4/systems/123/consumption_lifetime": `{"start_date":"2026-01-01","system_id":123,"consumption":[3,4]}`,
	}, 200)
	fromStore = false
	p, err := reportEnergy(cloudClient, "123", "", "")
	if err != nil || len(p.Production) != 2 {
		t.Errorf("energy: %v %v", p, err)
	}
	c, err := reportConsumption(cloudClient, "123", "", "")
	if err != nil || len(c.Consumption) != 2 {
		t.Errorf("consumption: %v %v", c, err)
	}

	fromStore = true
	if _, err := reportEnergy(cloudClient, "abc", "", ""); err == nil {
		t.Error("non-numeric system ID must fail from the store")
	}
	if _, err := reportConsumption(cloudClient, "abc", "", ""); err == nil {
		t.Error("non-numeric system ID must fail from the store")
	}
	if _, err := reportEnergy(cloudClient, "123", "", ""); err == nil || !strings.Contains(err.Error(), "sync") {
		t.Errorf("empty store should tell the user to sync: %v", err)
	}
}

func TestStorePathResolution(t *testing.T) {
	origPath, origCfg := storePathFlag, configFile
	defer func() { storePathFlag, configFile = origPath, origCfg }()
	storePathFlag, configFile = "", "/home/u/.enphase/config"
	if got := storePath(); got != "/home/u/.enphase/data.db" {
		t.Errorf("default = %q", got)
	}
	storePathFlag = "/custom/x.db"
	if got := storePath(); got != "/custom/x.db" {
		t.Errorf("flag = %q", got)
	}
}

func TestOpenStoreErrorIsWrapped(t *testing.T) {
	origPath := storePathFlag
	defer func() { storePathFlag = origPath; closeStores() }()
	blocker := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(blocker, []byte("x"), 0o600)
	storePathFlag = filepath.Join(blocker, "data.db")
	if _, err := openStore(); err == nil || !strings.Contains(err.Error(), "opening store") {
		t.Errorf("err = %v", err)
	}
}

func TestFormatSyncResultAndStats(t *testing.T) {
	if out := formatSyncResult(&store.SyncResult{}, false); !strings.Contains(out, "up to date") {
		t.Errorf("empty: %q", out)
	}
	full := &store.SyncResult{Ranges: []store.SyncRange{{Start: "", End: "2026-01-10"}}, APICalls: 2, RowsWritten: 10, Warnings: []string{"consumption unavailable"}}
	out := formatSyncResult(full, false)
	for _, want := range []string{"Synced", "beginning of history", "2026-01-10", "10 day(s)", "Warning: consumption unavailable"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	dry := formatSyncResult(&store.SyncResult{Ranges: []store.SyncRange{{Start: "2026-01-05", End: "2026-01-10"}}, APICalls: 2}, true)
	if !strings.Contains(dry, "Would sync 2026-01-05") || strings.Contains(dry, "written") {
		t.Errorf("dry: %q", dry)
	}
	if got := formatStoreStats(&store.Stats{}); strings.Contains(got, "Coverage") {
		t.Errorf("empty stats should omit coverage: %q", got)
	}
}
