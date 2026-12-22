package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

// cloudCallsPerRange is how many API calls one daily range costs: production
// plus consumption.
const cloudCallsPerRange = 2

// SyncOptions tunes Sync.
type SyncOptions struct {
	// Since forces the start date (YYYY-MM-DD) instead of resuming from the cursor.
	Since string
	// DryRun plans the range and call count without calling the API or writing.
	DryRun bool
	// Now is the clock (default time.Now); today is excluded as incomplete.
	Now time.Time
}

// SyncRange is one date range to fetch. An empty Start means "from the
// beginning of the system's history".
type SyncRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// SyncResult reports what a sync did, or would do on a dry run.
type SyncResult struct {
	Ranges      []SyncRange `json:"ranges"`
	APICalls    int         `json:"api_calls"`
	RowsWritten int         `json:"rows_written"`
	Cursor      string      `json:"cursor,omitempty"`
	Warnings    []string    `json:"warnings,omitempty"`
}

// Sync backfills daily production and consumption into the store, fetching
// only days after the cursor (or from opts.Since). The cursor advances in the
// same transaction as the rows, so a failure never skips data.
func Sync(ctx context.Context, client *lib.Client, s *Store, systemID string, opts SyncOptions) (*SyncResult, error) {
	sysID, err := strconv.Atoi(systemID)
	if err != nil {
		return nil, fmt.Errorf("invalid system ID %q: must be numeric", systemID)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	end := now.AddDate(0, 0, -1).Format(dateLayout)

	start, err := resolveStart(ctx, s, sysID, opts.Since)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{}
	if start != "" && start > end {
		return res, nil // already up to date
	}
	res.Ranges = []SyncRange{{Start: start, End: end}}
	res.APICalls = cloudCallsPerRange
	if opts.DryRun {
		return res, nil
	}

	prod, err := client.GetEnergyLifetimeCtx(ctx, systemID, start, end)
	if err != nil {
		return nil, fmt.Errorf("fetching production: %w", err)
	}
	cons, err := client.GetConsumptionLifetimeCtx(ctx, systemID, start, end)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Not every system has a consumption meter; keep the production data.
		res.Warnings = append(res.Warnings, fmt.Sprintf("consumption unavailable: %v", err))
		cons = nil
	}

	rows := clampRows(lib.BuildDailyRows(prod, cons, 0), start, end)
	if len(rows) == 0 {
		return res, nil
	}
	cursor, err := dayStart(rows[len(rows)-1].Date)
	if err != nil {
		return nil, err
	}
	if err := s.CommitDaily(ctx, sysID, rows, cursor); err != nil {
		return nil, fmt.Errorf("saving to store: %w", err)
	}
	res.RowsWritten = len(rows)
	res.Cursor = cursor.Format(dateLayout)
	return res, nil
}

// resolveStart picks the first date to fetch: --since wins, then the day
// after the cursor, else empty (full history).
func resolveStart(ctx context.Context, s *Store, sysID int, since string) (string, error) {
	if since != "" {
		if _, err := dayStart(since); err != nil {
			return "", fmt.Errorf("--since must be YYYY-MM-DD, got %q", since)
		}
		return since, nil
	}
	cur, ok, err := s.DailyCursor(ctx, sysID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	return cur.AddDate(0, 0, 1).Format(dateLayout), nil
}

// clampRows keeps rows within [start, end]; the API may return days outside
// the requested range. An empty start means no lower bound.
func clampRows(rows []lib.DailyRow, start, end string) []lib.DailyRow {
	out := rows[:0]
	for _, r := range rows {
		if (start == "" || r.Date >= start) && r.Date <= end {
			out = append(out, r)
		}
	}
	return out
}
