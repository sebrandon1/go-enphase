package store

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

// fakeCloud serves energy_lifetime and consumption_lifetime honoring the
// start_date/end_date params, counting every request.
type fakeCloud struct {
	hits        atomic.Int32
	failProd    atomic.Bool
	failConsume atomic.Bool
	srv         *httptest.Server
	history     string // first day of history
}

func newFakeCloud(t *testing.T) *fakeCloud {
	t.Helper()
	f := &fakeCloud{history: "2026-01-01"}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		kind := "production"
		if strings.HasSuffix(r.URL.Path, "consumption_lifetime") {
			kind = "consumption"
			if f.failConsume.Load() {
				http.Error(w, "no meter", http.StatusBadRequest)
				return
			}
		} else if f.failProd.Load() {
			http.Error(w, "boom", http.StatusBadRequest)
			return
		}
		start := r.URL.Query().Get("start_date")
		if start == "" {
			start = f.history
		}
		end := r.URL.Query().Get("end_date")
		s, _ := time.Parse(dateLayout, start)
		e, _ := time.Parse(dateLayout, end)
		var vals []string
		for d := s; !d.After(e); d = d.AddDate(0, 0, 1) {
			vals = append(vals, fmt.Sprint(1000+d.Day()))
		}
		fmt.Fprintf(w, `{"start_date":%q,"system_id":42,%q:[%s]}`, start, kind, strings.Join(vals, ","))
	}))
	orig := lib.CloudBaseURL
	lib.CloudBaseURL = f.srv.URL
	t.Cleanup(func() { lib.CloudBaseURL = orig; f.srv.Close() })
	return f
}

func cloudClient(t *testing.T) *lib.Client {
	c, err := lib.NewClient("k", "t")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var testNow = time.Date(2026, 1, 11, 12, 0, 0, 0, time.UTC) // yesterday = 2026-01-10

func TestSyncFirstRunFetchesAllThenSecondRunMakesZeroCalls(t *testing.T) {
	ctx := context.Background()
	f := newFakeCloud(t)
	s := openTemp(t)
	c := cloudClient(t)

	res, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if res.RowsWritten != 10 || res.Cursor != "2026-01-10" || f.hits.Load() != 2 {
		t.Fatalf("first run: %+v hits=%d", res, f.hits.Load())
	}
	if res.Ranges[0].Start != "" || res.Ranges[0].End != "2026-01-10" {
		t.Errorf("first run should request full history: %+v", res.Ranges)
	}

	f.hits.Store(0)
	res, err = Sync(ctx, c, s, "42", SyncOptions{Now: testNow})
	if err != nil || f.hits.Load() != 0 || res.RowsWritten != 0 || len(res.Ranges) != 0 {
		t.Errorf("second run should do nothing: %+v err=%v hits=%d", res, err, f.hits.Load())
	}
}

func TestSyncResumesFromCursorFetchingOnlyNewDays(t *testing.T) {
	ctx := context.Background()
	f := newFakeCloud(t)
	s := openTemp(t)
	c := cloudClient(t)
	if _, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow}); err != nil {
		t.Fatal(err)
	}

	f.hits.Store(0)
	later := testNow.AddDate(0, 0, 3) // yesterday = 2026-01-13
	res, err := Sync(ctx, c, s, "42", SyncOptions{Now: later})
	if err != nil {
		t.Fatal(err)
	}
	if res.RowsWritten != 3 || f.hits.Load() != 2 || res.Ranges[0].Start != "2026-01-11" || res.Ranges[0].End != "2026-01-13" {
		t.Errorf("incremental: %+v hits=%d", res, f.hits.Load())
	}
	rows, _ := s.DailyRows(ctx, 42, "", "")
	if len(rows) != 13 {
		t.Errorf("total rows = %d, want 13 (no duplicates)", len(rows))
	}
}

func TestSyncFailureLeavesCursorUnchanged(t *testing.T) {
	ctx := context.Background()
	f := newFakeCloud(t)
	s := openTemp(t)
	c := cloudClient(t)
	if _, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow}); err != nil {
		t.Fatal(err)
	}
	before, _, _ := s.DailyCursor(ctx, 42)

	f.failProd.Store(true)
	if _, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow.AddDate(0, 0, 5)}); err == nil {
		t.Fatal("expected error")
	}
	if after, _, _ := s.DailyCursor(ctx, 42); !after.Equal(before) {
		t.Errorf("cursor moved from %v to %v on failure", before, after)
	}
	f.failProd.Store(false)
	res, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow.AddDate(0, 0, 5)})
	if err != nil || res.RowsWritten != 5 {
		t.Errorf("retry after failure: %+v %v", res, err)
	}
}

func TestSyncToleratesMissingConsumption(t *testing.T) {
	ctx := context.Background()
	f := newFakeCloud(t)
	f.failConsume.Store(true)
	s := openTemp(t)
	res, err := Sync(ctx, cloudClient(t), s, "42", SyncOptions{Now: testNow})
	if err != nil || res.RowsWritten != 10 || len(res.Warnings) != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	rows, _ := s.DailyRows(ctx, 42, "", "")
	if rows[0].ProductionWh == 0 || rows[0].ConsumptionWh != 0 {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestSyncDryRunMakesNoCallsAndWritesNothing(t *testing.T) {
	ctx := context.Background()
	f := newFakeCloud(t)
	s := openTemp(t)
	res, err := Sync(ctx, cloudClient(t), s, "42", SyncOptions{Now: testNow, DryRun: true})
	if err != nil || res.APICalls != 2 || len(res.Ranges) != 1 || f.hits.Load() != 0 {
		t.Errorf("res=%+v err=%v hits=%d", res, err, f.hits.Load())
	}
	if st, _ := s.Stats(ctx); st.DailyRows != 0 {
		t.Error("dry run wrote rows")
	}
}

func TestSyncSinceOverridesCursor(t *testing.T) {
	ctx := context.Background()
	f := newFakeCloud(t)
	s := openTemp(t)
	c := cloudClient(t)
	_, _ = Sync(ctx, c, s, "42", SyncOptions{Now: testNow})
	f.hits.Store(0)
	res, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow, Since: "2026-01-08"})
	if err != nil || res.RowsWritten != 3 || res.Ranges[0].Start != "2026-01-08" {
		t.Errorf("res=%+v err=%v", res, err)
	}
}

func TestSyncValidatesInput(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	c := cloudClient(t)
	if _, err := Sync(ctx, c, s, "abc", SyncOptions{}); err == nil {
		t.Error("non-numeric system ID must fail")
	}
	if _, err := Sync(ctx, c, s, "42", SyncOptions{Since: "yesterday"}); err == nil {
		t.Error("bad --since must fail")
	}
	if res, err := Sync(ctx, c, s, "42", SyncOptions{Now: testNow, Since: "2026-02-01"}); err != nil || len(res.Ranges) != 0 {
		t.Errorf("since in the future should be a no-op: %+v %v", res, err)
	}
}

func TestSyncClampsRowsOutsideRange(t *testing.T) {
	in := []lib.DailyRow{{Date: "2026-01-01"}, {Date: "2026-01-05"}, {Date: "2026-01-09"}}
	if got := clampRows(append([]lib.DailyRow{}, in...), "2026-01-02", "2026-01-08"); len(got) != 1 || got[0].Date != "2026-01-05" {
		t.Errorf("clamp = %v", got)
	}
	if got := clampRows(append([]lib.DailyRow{}, in...), "", "2026-01-05"); len(got) != 2 {
		t.Errorf("open start = %v", got)
	}
}
