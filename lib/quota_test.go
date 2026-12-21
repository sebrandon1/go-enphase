package lib

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestTracker(t *testing.T, limit int, now *time.Time) *QuotaTracker {
	t.Helper()
	q := NewQuotaTracker(filepath.Join(t.TempDir(), "sub", "quota.json"), limit)
	q.Warn = nil
	q.now = func() time.Time { return *now }
	return q
}

func TestQuotaCountsAndPersists(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	q := newTestTracker(t, 100, &now)
	for i := 0; i < 3; i++ {
		if err := q.Reserve(); err != nil {
			t.Fatal(err)
		}
	}
	if q.UsedThisMonth() != 3 || q.UsedLastMinute() != 3 || q.Remaining() != 97 {
		t.Errorf("used=%d minute=%d remaining=%d", q.UsedThisMonth(), q.UsedLastMinute(), q.Remaining())
	}

	// A new tracker on the same file sees the same counts (survives restarts).
	again := NewQuotaTracker(q.path, 100)
	again.now = q.now
	if again.UsedThisMonth() != 3 {
		t.Errorf("restart lost count: %d", again.UsedThisMonth())
	}
	info, err := os.Stat(q.path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 600", perm)
	}
}

func TestQuotaLastMinuteWindowSlides(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	q := newTestTracker(t, 100, &now)
	_ = q.Reserve()
	now = now.Add(59 * time.Second)
	if q.UsedLastMinute() != 1 {
		t.Error("call 59s ago should still count")
	}
	now = now.Add(2 * time.Second)
	if q.UsedLastMinute() != 0 {
		t.Error("call 61s ago should have expired")
	}
	if q.UsedThisMonth() != 1 {
		t.Error("monthly count must not slide")
	}
}

func TestQuotaResetsOnMonthRollover(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	q := newTestTracker(t, 100, &now)
	_ = q.Reserve()
	now = now.Add(2 * time.Minute) // January
	if q.UsedThisMonth() != 0 {
		t.Errorf("count after rollover = %d, want 0", q.UsedThisMonth())
	}
}

func TestQuotaRefusesAtLimitUnlessIgnored(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	q := newTestTracker(t, 2, &now)
	_ = q.Reserve()
	_ = q.Reserve()
	err := q.Reserve()
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
	if q.UsedThisMonth() != 2 {
		t.Error("a refused call must not be counted")
	}
	q.Ignore = true
	if err := q.Reserve(); err != nil {
		t.Errorf("Ignore should allow calls: %v", err)
	}
}

func TestQuotaWarnsOnceAt80Percent(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	q := newTestTracker(t, 10, &now)
	var buf bytes.Buffer
	q.Warn = &buf
	for i := 0; i < 7; i++ {
		_ = q.Reserve()
	}
	if buf.Len() != 0 {
		t.Errorf("warned too early: %q", buf.String())
	}
	_ = q.Reserve() // 8th = 80%
	_ = q.Reserve()
	if got := strings.Count(buf.String(), "Warning"); got != 1 {
		t.Errorf("warnings = %d, want 1: %q", got, buf.String())
	}
}

func TestQuotaRecoversFromCorruptFile(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	q := newTestTracker(t, 10, &now)
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q.path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if q.UsedThisMonth() != 0 {
		t.Error("corrupt file should read as empty")
	}
	if err := q.Reserve(); err != nil || q.UsedThisMonth() != 1 {
		t.Errorf("Reserve after corruption: err=%v used=%d", err, q.UsedThisMonth())
	}
}

func TestQuotaConcurrentReserves(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	q := newTestTracker(t, 1000, &now)
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := q.Reserve(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if q.UsedThisMonth() != 25 {
		t.Errorf("count = %d, want 25", q.UsedThisMonth())
	}
}

func TestQuotaSaveFailure(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	_ = os.WriteFile(blocker, []byte("x"), 0o600)
	q := NewQuotaTracker(filepath.Join(blocker, "quota.json"), 10) // parent is a file
	q.now = func() time.Time { return now }
	if err := q.Reserve(); err == nil {
		t.Error("expected error when the state file cannot be written")
	}
}

func TestNewQuotaTrackerDefaultsLimit(t *testing.T) {
	if q := NewQuotaTracker("x", 0); q.Limit != DefaultMonthlyQuota {
		t.Errorf("limit = %d", q.Limit)
	}
}
