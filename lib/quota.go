package lib

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DefaultMonthlyQuota is the free Watt plan's monthly call allowance. The
// Enphase developer portal is the authority; override with ENPHASE_MONTHLY_QUOTA.
const DefaultMonthlyQuota = 1000

// PerMinuteQuota is the free Watt plan's per-minute call allowance.
const PerMinuteQuota = 10

// quotaWarnFraction is the share of the monthly limit at which a warning is printed.
const quotaWarnFraction = 0.8

// ErrQuotaExceeded is returned when the monthly quota is used up.
var ErrQuotaExceeded = errors.New("monthly API quota exhausted (pass --ignore-quota to override)")

// quotaState is the on-disk shape. Only a month counter and the last minute of
// timestamps are kept, so the file stays tiny however many calls are made.
type quotaState struct {
	Month  string  `json:"month"` // YYYY-MM
	Count  int     `json:"count"`
	Recent []int64 `json:"recent"` // unix seconds, last 60s only
}

// QuotaTracker counts cloud API calls in a small JSON file so usage survives
// restarts. It is safe for concurrent use within one process; concurrent
// processes may race on the file and under-count slightly, which is
// acceptable for a soft budget.
type QuotaTracker struct {
	// Limit is the monthly allowance (default DefaultMonthlyQuota).
	Limit int
	// Ignore disables the hard stop at 100%; warnings still print.
	Ignore bool
	// Warn receives the 80% warning (default os.Stderr).
	Warn io.Writer

	path   string
	now    func() time.Time
	mu     sync.Mutex
	warned bool
}

// NewQuotaTracker returns a tracker persisting to path.
func NewQuotaTracker(path string, limit int) *QuotaTracker {
	if limit <= 0 {
		limit = DefaultMonthlyQuota
	}
	return &QuotaTracker{Limit: limit, Warn: os.Stderr, path: path, now: time.Now}
}

func (q *QuotaTracker) load() quotaState {
	var s quotaState
	b, err := os.ReadFile(q.path)
	if err != nil || json.Unmarshal(b, &s) != nil {
		s = quotaState{} // missing or corrupt: start fresh
	}
	return q.normalize(s)
}

// normalize resets the counter on month rollover and drops stale timestamps.
func (q *QuotaTracker) normalize(s quotaState) quotaState {
	now := q.now()
	if month := now.Format("2006-01"); s.Month != month {
		s = quotaState{Month: month}
	}
	cutoff := now.Add(-time.Minute).Unix()
	kept := s.Recent[:0]
	for _, ts := range s.Recent {
		if ts > cutoff {
			kept = append(kept, ts)
		}
	}
	s.Recent = kept
	return s
}

func (q *QuotaTracker) save(s quotaState) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(q.path), ".quota-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), q.path)
}

// UsedThisMonth returns the calls recorded in the current calendar month.
func (q *QuotaTracker) UsedThisMonth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.load().Count
}

// UsedLastMinute returns the calls recorded in the last 60 seconds.
func (q *QuotaTracker) UsedLastMinute() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.load().Recent)
}

// Remaining returns the calls left this month (never negative).
func (q *QuotaTracker) Remaining() int {
	return max(q.Limit-q.UsedThisMonth(), 0)
}

// Reserve is called before each cloud request. It returns ErrQuotaExceeded at
// 100% (unless Ignore is set), otherwise records the call and prints a one-time
// warning once usage passes 80%.
func (q *QuotaTracker) Reserve() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.load()
	if s.Count >= q.Limit && !q.Ignore {
		return fmt.Errorf("%w: %d of %d calls used this month", ErrQuotaExceeded, s.Count, q.Limit)
	}
	s.Count++
	s.Recent = append(s.Recent, q.now().Unix())
	if err := q.save(s); err != nil {
		return fmt.Errorf("saving quota state: %w", err)
	}
	if !q.warned && q.Warn != nil && float64(s.Count) >= quotaWarnFraction*float64(q.Limit) {
		q.warned = true
		fmt.Fprintf(q.Warn, "Warning: %d of %d monthly API calls used (%.0f%%)\n", s.Count, q.Limit, 100*float64(s.Count)/float64(q.Limit))
	}
	return nil
}
