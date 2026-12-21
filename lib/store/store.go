// Package store is go-enphase's local SQLite database: daily energy history,
// interval samples, inverter snapshots and sync cursors. It uses the pure-Go
// modernc.org/sqlite driver so cross-compilation keeps working.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // database/sql driver
)

// DefaultPerm and DirPerm match lib/config.go: private to the user.
const (
	filePerm = 0o600
	dirPerm  = 0o700
)

// migrations are applied in order; index+1 is the schema version. Never edit
// an applied migration, only append.
var migrations = []string{
	// v1
	`CREATE TABLE daily (
		system_id      INTEGER NOT NULL,
		date           TEXT    NOT NULL,
		production_wh  INTEGER NOT NULL DEFAULT 0,
		consumption_wh INTEGER NOT NULL DEFAULT 0,
		import_wh      INTEGER NOT NULL DEFAULT 0,
		export_wh      INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (system_id, date)
	);
	CREATE TABLE interval (
		system_id INTEGER NOT NULL,
		ts        INTEGER NOT NULL,
		kind      TEXT    NOT NULL,
		value     REAL    NOT NULL,
		PRIMARY KEY (system_id, ts, kind)
	);
	CREATE TABLE inverter_snapshot (
		ts        INTEGER NOT NULL,
		serial    TEXT    NOT NULL,
		watts     INTEGER NOT NULL,
		max_watts INTEGER NOT NULL,
		PRIMARY KEY (ts, serial)
	);
	CREATE TABLE sync_cursor (
		system_id INTEGER NOT NULL,
		dataset   TEXT    NOT NULL,
		last_ts   INTEGER NOT NULL,
		PRIMARY KEY (system_id, dataset)
	);`,
}

// Store is an open database. It is safe for concurrent use.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens (creating if needed) the database at path with a 0700 parent
// directory and a 0600 file, then applies pending migrations.
func Open(path string) (*Store, error) {
	return open(path, migrations)
}

func open(path string, migs []string) (*Store, error) {
	if path == "" {
		return nil, errors.New("store path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return nil, fmt.Errorf("creating store directory: %w", err)
	}
	// Create the file ourselves so it never exists with a wider mode.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, filePerm)
	if err != nil {
		return nil, fmt.Errorf("creating store file: %w", err)
	}
	f.Close()
	if err := os.Chmod(path, filePerm); err != nil {
		return nil, fmt.Errorf("securing store file: %w", err)
	}

	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("opening store: %w", err)
	}
	s := &Store{db: db, path: path}
	if err := s.migrate(context.Background(), migs); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// migrate applies every migration newer than the recorded schema version,
// each in its own transaction together with its version bump.
func (s *Store) migrate(ctx context.Context, migs []string) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("creating schema_version: %w", err)
	}
	current, err := s.version(ctx)
	if err != nil {
		return err
	}
	if current > len(migs) {
		return fmt.Errorf("database schema v%d is newer than this build supports (v%d); upgrade go-enphase", current, len(migs))
	}
	for v := current; v < len(migs); v++ {
		if err := s.applyMigration(ctx, v+1, migs[v]); err != nil {
			return fmt.Errorf("migration v%d: %w", v+1, err)
		}
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int, stmt string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, version)
		return err
	})
}

// Version returns the current schema version.
func (s *Store) Version(ctx context.Context) (int, error) { return s.version(ctx) }

func (s *Store) version(ctx context.Context) (int, error) {
	var v sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("reading schema version: %w", err)
	}
	return int(v.Int64), nil
}

// tx runs fn in a transaction, committing only if fn succeeds.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Vacuum compacts the database file.
func (s *Store) Vacuum(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	return nil
}

// dateLayout is the stored date format.
const dateLayout = "2006-01-02"

// dayStart converts a YYYY-MM-DD date to a UTC midnight time.
func dayStart(date string) (time.Time, error) {
	return time.ParseInLocation(dateLayout, date, time.UTC)
}

// osStat returns the file size, kept separate so Stats stays readable.
func osStat(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}
