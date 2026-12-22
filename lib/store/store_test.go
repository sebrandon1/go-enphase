package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "sub", "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func rows(dates ...string) []lib.DailyRow {
	var out []lib.DailyRow
	for i, d := range dates {
		out = append(out, lib.DailyRow{Date: d, ProductionWh: 1000 * (i + 1), ConsumptionWh: 500 * (i + 1)})
	}
	return out
}

func TestOpenCreatesPrivateFileAndDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "newdir")
	path := filepath.Join(dir, "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %o, want %o", p, info.Mode().Perm(), want)
		}
	}
	if s.Path() != path {
		t.Errorf("Path() = %q", s.Path())
	}
}

func TestOpenTightensLooseExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Error("empty path must fail")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(blocker, []byte("x"), 0o600)
	if _, err := Open(filepath.Join(blocker, "data.db")); err == nil {
		t.Error("a file where the directory should be must fail")
	}
	garbage := filepath.Join(t.TempDir(), "data.db")
	_ = os.WriteFile(garbage, []byte("this is not a sqlite database at all, just text padding......"), 0o600)
	if _, err := Open(garbage); err == nil {
		t.Error("a non-database file must fail")
	}
}

func TestMigrationsApplyOnceAndPreserveData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "data.db")
	s1, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s1.Version(ctx); v != 1 {
		t.Fatalf("version = %d, want 1", v)
	}
	if err := s1.UpsertDaily(ctx, 7, rows("2026-01-01")); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	// Re-opening with an extra migration upgrades in place and keeps the data.
	v2 := append(append([]string{}, migrations...), `ALTER TABLE daily ADD COLUMN note TEXT`)
	s2, err := open(path, v2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if v, _ := s2.Version(ctx); v != 2 {
		t.Errorf("version = %d, want 2", v)
	}
	got, err := s2.DailyRows(ctx, 7, "", "")
	if err != nil || len(got) != 1 || got[0].ProductionWh != 1000 {
		t.Errorf("data lost across migration: %v %v", got, err)
	}
	if _, err := s2.db.ExecContext(ctx, `UPDATE daily SET note = 'x'`); err != nil {
		t.Errorf("v2 column missing: %v", err)
	}
}

func TestOpenRejectsNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v2 := append(append([]string{}, migrations...), `CREATE TABLE extra (x INTEGER)`)
	s, err := open(path, v2)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(path); err == nil {
		t.Error("an older binary must refuse a newer schema")
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	bad := append(append([]string{}, migrations...), `CREATE TABLE ok_table (x INTEGER); THIS IS NOT SQL;`)
	if _, err := open(path, bad); err == nil {
		t.Fatal("expected migration error")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`SELECT 1 FROM ok_table`); err == nil {
		t.Error("partial migration was not rolled back")
	}
	if v, _ := s.Version(context.Background()); v != 1 {
		t.Errorf("version = %d, want 1", v)
	}
}

func TestUpsertDailyIsIdempotentAndUpdates(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	in := rows("2026-01-01", "2026-01-02")
	for i := 0; i < 3; i++ {
		if err := s.UpsertDaily(ctx, 1, in); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.DailyRows(ctx, 1, "", "")
	if len(got) != 2 {
		t.Fatalf("rows = %d, want 2 after repeated upserts", len(got))
	}

	in[0].ProductionWh = 9999
	_ = s.UpsertDaily(ctx, 1, in[:1])
	got, _ = s.DailyRows(ctx, 1, "", "")
	if got[0].ProductionWh != 9999 || got[1].ProductionWh != 2000 {
		t.Errorf("update not applied correctly: %+v", got)
	}
	if got[0].ProductionKWh != 9.999 || got[0].NetKWh != 9.999-0.5 {
		t.Errorf("derived fields wrong: %+v", got[0])
	}
}

func TestUpsertDailyRejectsBadDateAndRollsBack(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	bad := append(rows("2026-01-01"), lib.DailyRow{Date: "not-a-date"})
	if err := s.UpsertDaily(ctx, 1, bad); err == nil {
		t.Fatal("expected error")
	}
	if got, _ := s.DailyRows(ctx, 1, "", ""); len(got) != 0 {
		t.Errorf("transaction must roll back, found %d rows", len(got))
	}
}

func TestDailyRowsRangeAndSystemIsolation(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.UpsertDaily(ctx, 1, rows("2026-01-01", "2026-01-02", "2026-01-03"))
	_ = s.UpsertDaily(ctx, 2, rows("2026-01-02"))
	got, _ := s.DailyRows(ctx, 1, "2026-01-02", "2026-01-02")
	if len(got) != 1 || got[0].Date != "2026-01-02" {
		t.Errorf("range filter: %+v", got)
	}
	if got, _ := s.DailyRows(ctx, 1, "2026-01-02", ""); len(got) != 2 {
		t.Errorf("open end: %d", len(got))
	}
	ids, err := s.SystemIDs(ctx)
	if err != nil || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Errorf("ids = %v %v", ids, err)
	}
}

func TestLifetimeRebuildFillsGapsAndMatchesAPIShape(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.UpsertDaily(ctx, 1, []lib.DailyRow{
		{Date: "2026-01-01", ProductionWh: 100, ConsumptionWh: 10},
		{Date: "2026-01-04", ProductionWh: 400, ConsumptionWh: 40},
	})
	prod, err := s.EnergyLifetime(ctx, 1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{100, 0, 0, 400}
	if prod.StartDate != "2026-01-01" || prod.SystemID != 1 || len(prod.Production) != 4 {
		t.Fatalf("prod = %+v", prod)
	}
	for i, v := range want {
		if prod.Production[i] != v {
			t.Errorf("production[%d] = %d, want %d", i, prod.Production[i], v)
		}
	}
	cons, _ := s.ConsumptionLifetime(ctx, 1, "", "")
	if cons.Consumption[3] != 40 {
		t.Errorf("consumption = %v", cons.Consumption)
	}

	// The rebuilt series feeds the existing report code unchanged.
	got := lib.BuildDailyRows(prod, cons, 0)
	if len(got) != 4 || got[3].ProductionWh != 400 {
		t.Errorf("BuildDailyRows over store data: %+v", got)
	}
}

func TestLifetimeNoDataIsActionable(t *testing.T) {
	s := openTemp(t)
	if _, err := s.EnergyLifetime(context.Background(), 1, "", ""); !errors.Is(err, ErrNoData) {
		t.Errorf("err = %v, want ErrNoData", err)
	}
	if _, err := s.ConsumptionLifetime(context.Background(), 1, "2030-01-01", "2030-01-02"); !errors.Is(err, ErrNoData) {
		t.Errorf("err = %v, want ErrNoData", err)
	}
}

func TestCommitDailyAdvancesCursorAtomically(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if _, ok, _ := s.DailyCursor(ctx, 1); ok {
		t.Error("fresh store has no cursor")
	}
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := s.CommitDaily(ctx, 1, rows("2026-01-01", "2026-01-02"), day); err != nil {
		t.Fatal(err)
	}
	cur, ok, _ := s.DailyCursor(ctx, 1)
	if !ok || !cur.Equal(day) {
		t.Errorf("cursor = %v %v", cur, ok)
	}

	// A bad row aborts the commit: neither rows nor cursor change.
	next := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
	if err := s.CommitDaily(ctx, 1, []lib.DailyRow{{Date: "bogus"}}, next); err == nil {
		t.Fatal("expected error")
	}
	if cur, _, _ := s.DailyCursor(ctx, 1); !cur.Equal(day) {
		t.Errorf("cursor moved on failed commit: %v", cur)
	}
}

func TestInvertersStatsAndVacuum(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	ts := time.Unix(1700000000, 0)
	inv := []lib.InverterReading{{SerialNumber: "SN1", LastReportWatts: 200, MaxReportWatts: 290}, {SerialNumber: "SN2", LastReportWatts: 210, MaxReportWatts: 290}}
	for i := 0; i < 2; i++ { // idempotent
		if err := s.RecordInverters(ctx, ts, inv); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.UpsertDaily(ctx, 1, rows("2026-01-01", "2026-01-05"))

	st, err := s.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.DailyRows != 2 || st.InverterSnapshots != 2 || st.IntervalRows != 0 || st.Systems != 1 ||
		st.FirstDate != "2026-01-01" || st.LastDate != "2026-01-05" || st.SchemaVersion != 1 || st.SizeBytes == 0 {
		t.Errorf("stats = %+v", st)
	}
	if err := s.Vacuum(ctx); err != nil {
		t.Errorf("vacuum: %v", err)
	}

	empty, _ := openTemp(t).Stats(ctx)
	if empty.DailyRows != 0 || empty.FirstDate != "" {
		t.Errorf("empty stats = %+v", empty)
	}
}

func TestConcurrentReadersAndWriterNeverLock(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.UpsertDaily(ctx, 1, rows("2026-01-01"))

	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := s.DailyRows(ctx, 1, "", ""); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := s.UpsertDaily(ctx, 1, rows("2026-02-01")); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent access error: %v", err)
	}
}

func TestInverterSamples(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		ts := t0.Add(time.Duration(i) * time.Hour)
		inv := []lib.InverterReading{{SerialNumber: "B", LastReportWatts: 200 + i}, {SerialNumber: "A", LastReportWatts: 100 + i}}
		if err := s.RecordInverters(ctx, ts, inv); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.InverterSamples(ctx, time.Time{}, time.Time{})
	if err != nil || len(all) != 6 {
		t.Fatalf("all = %d err %v", len(all), err)
	}
	if all[0].Serial != "A" || all[0].Watts != 100 || !all[0].TS.Equal(t0) || all[1].Serial != "B" {
		t.Errorf("ordering/fields: %+v", all[:2])
	}
	mid, _ := s.InverterSamples(ctx, t0.Add(time.Hour), t0.Add(time.Hour))
	if len(mid) != 2 || mid[0].Watts != 101 {
		t.Errorf("inclusive range = %+v", mid)
	}
	if none, err := s.InverterSamples(ctx, t0.Add(24*time.Hour), time.Time{}); err != nil || len(none) != 0 {
		t.Errorf("empty range: %v %v", none, err)
	}
}
