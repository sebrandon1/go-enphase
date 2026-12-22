package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

// ErrNoData is returned when a query matches no stored days.
var ErrNoData = errors.New("no data in the local store for that range; run: go-enphase sync")

// datasetDaily is the sync_cursor dataset name for daily energy.
const datasetDaily = "daily"

// UpsertDaily inserts or updates daily rows for a system in one transaction.
// Re-running with the same rows is a no-op.
func (s *Store) UpsertDaily(ctx context.Context, systemID int, rows []lib.DailyRow) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return upsertDaily(ctx, tx, systemID, rows) })
}

func upsertDaily(ctx context.Context, tx *sql.Tx, systemID int, rows []lib.DailyRow) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO daily (system_id, date, production_wh, consumption_wh)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (system_id, date) DO UPDATE SET
			production_wh = excluded.production_wh,
			consumption_wh = excluded.consumption_wh`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := dayStart(r.Date); err != nil {
			return fmt.Errorf("invalid date %q: %w", r.Date, err)
		}
		if _, err := stmt.ExecContext(ctx, systemID, r.Date, r.ProductionWh, r.ConsumptionWh); err != nil {
			return err
		}
	}
	return nil
}

// CommitDaily upserts rows and advances the daily sync cursor to cursor in a
// single transaction, so the cursor only moves when the data is durable.
func (s *Store) CommitDaily(ctx context.Context, systemID int, rows []lib.DailyRow, cursor time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := upsertDaily(ctx, tx, systemID, rows); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sync_cursor (system_id, dataset, last_ts) VALUES (?, ?, ?)
			ON CONFLICT (system_id, dataset) DO UPDATE SET last_ts = excluded.last_ts`,
			systemID, datasetDaily, cursor.Unix())
		return err
	})
}

// DailyCursor returns the last fully synced date for a system.
func (s *Store) DailyCursor(ctx context.Context, systemID int) (time.Time, bool, error) {
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT last_ts FROM sync_cursor WHERE system_id = ? AND dataset = ?`,
		systemID, datasetDaily).Scan(&ts)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(ts, 0).UTC(), true, nil
}

// DailyRows returns stored days for a system between start and end inclusive
// (either may be empty for open-ended), oldest first, in the same shape the
// reports already use.
func (s *Store) DailyRows(ctx context.Context, systemID int, start, end string) ([]lib.DailyRow, error) {
	if start == "" {
		start = "0000-01-01"
	}
	if end == "" {
		end = "9999-12-31"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT date, production_wh, consumption_wh FROM daily
		WHERE system_id = ? AND date >= ? AND date <= ? ORDER BY date`, systemID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lib.DailyRow
	for rows.Next() {
		var r lib.DailyRow
		if err := rows.Scan(&r.Date, &r.ProductionWh, &r.ConsumptionWh); err != nil {
			return nil, err
		}
		r.ProductionKWh = float64(r.ProductionWh) / 1000
		r.ConsumptionKWh = float64(r.ConsumptionWh) / 1000
		r.NetKWh = r.ProductionKWh - r.ConsumptionKWh
		out = append(out, r)
	}
	return out, rows.Err()
}

// EnergyLifetime rebuilds the cloud-shaped production series so existing report
// code can run unchanged. Missing days inside the range read as zero.
func (s *Store) EnergyLifetime(ctx context.Context, systemID int, start, end string) (*lib.EnergyLifetime, error) {
	rows, err := s.DailyRows(ctx, systemID, start, end)
	if err != nil {
		return nil, err
	}
	first, series, err := dense(rows, func(r lib.DailyRow) int { return r.ProductionWh })
	if err != nil {
		return nil, err
	}
	return &lib.EnergyLifetime{StartDate: first, SystemID: systemID, Production: series}, nil
}

// ConsumptionLifetime is the consumption counterpart of EnergyLifetime.
func (s *Store) ConsumptionLifetime(ctx context.Context, systemID int, start, end string) (*lib.ConsumptionLifetime, error) {
	rows, err := s.DailyRows(ctx, systemID, start, end)
	if err != nil {
		return nil, err
	}
	first, series, err := dense(rows, func(r lib.DailyRow) int { return r.ConsumptionWh })
	if err != nil {
		return nil, err
	}
	return &lib.ConsumptionLifetime{StartDate: first, SystemID: systemID, Consumption: series}, nil
}

// dense turns sparse dated rows into a contiguous per-day series starting at
// the first row's date, filling gaps with zero.
func dense(rows []lib.DailyRow, pick func(lib.DailyRow) int) (string, []int, error) {
	if len(rows) == 0 {
		return "", nil, ErrNoData
	}
	first, err := dayStart(rows[0].Date)
	if err != nil {
		return "", nil, err
	}
	last, err := dayStart(rows[len(rows)-1].Date)
	if err != nil {
		return "", nil, err
	}
	series := make([]int, int(last.Sub(first).Hours()/24)+1)
	for _, r := range rows {
		d, err := dayStart(r.Date)
		if err != nil {
			return "", nil, err
		}
		series[int(d.Sub(first).Hours()/24)] = pick(r)
	}
	return first.Format(dateLayout), series, nil
}

// SystemIDs lists the systems that have stored daily data.
func (s *Store) SystemIDs(ctx context.Context) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT system_id FROM daily ORDER BY system_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RecordInverters stores one inverter snapshot taken at ts.
func (s *Store) RecordInverters(ctx context.Context, ts time.Time, readings []lib.InverterReading) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO inverter_snapshot (ts, serial, watts, max_watts) VALUES (?, ?, ?, ?)
			ON CONFLICT (ts, serial) DO UPDATE SET watts = excluded.watts, max_watts = excluded.max_watts`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, r := range readings {
			if _, err := stmt.ExecContext(ctx, ts.Unix(), r.SerialNumber, r.LastReportWatts, r.MaxReportWatts); err != nil {
				return err
			}
		}
		return nil
	})
}

// Stats summarizes what the store holds.
type Stats struct {
	Path              string `json:"path"`
	SchemaVersion     int    `json:"schema_version"`
	Systems           int    `json:"systems"`
	DailyRows         int    `json:"daily_rows"`
	IntervalRows      int    `json:"interval_rows"`
	InverterSnapshots int    `json:"inverter_snapshots"`
	FirstDate         string `json:"first_date,omitempty"`
	LastDate          string `json:"last_date,omitempty"`
	SizeBytes         int64  `json:"size_bytes"`
}

// Stats returns row counts and date coverage.
func (s *Store) Stats(ctx context.Context) (*Stats, error) {
	st := &Stats{Path: s.path}
	var err error
	if st.SchemaVersion, err = s.version(ctx); err != nil {
		return nil, err
	}
	var first, last sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(DISTINCT system_id), MIN(date), MAX(date) FROM daily`).
		Scan(&st.DailyRows, &st.Systems, &first, &last); err != nil {
		return nil, err
	}
	st.FirstDate, st.LastDate = first.String, last.String
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM interval`).Scan(&st.IntervalRows); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inverter_snapshot`).Scan(&st.InverterSnapshots); err != nil {
		return nil, err
	}
	if info, err := osStat(s.path); err == nil {
		st.SizeBytes = info
	}
	return st, nil
}

// InverterSamples returns the stored inverter snapshots with since <= ts <= until,
// oldest first. A zero since or until leaves that side open.
func (s *Store) InverterSamples(ctx context.Context, since, until time.Time) ([]lib.InverterSample, error) {
	lo, hi := int64(0), int64(1)<<62
	if !since.IsZero() {
		lo = since.Unix()
	}
	if !until.IsZero() {
		hi = until.Unix()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ts, serial, watts FROM inverter_snapshot WHERE ts BETWEEN ? AND ? ORDER BY ts, serial`, lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lib.InverterSample
	for rows.Next() {
		var ts int64
		var smp lib.InverterSample
		if err := rows.Scan(&ts, &smp.Serial, &smp.Watts); err != nil {
			return nil, err
		}
		smp.TS = time.Unix(ts, 0)
		out = append(out, smp)
	}
	return out, rows.Err()
}
