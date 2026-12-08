// Package store is Jolt's SQLite cache (pure Go via modernc.org/sqlite).
//
// Writes are serialized through a Go mutex so optimistic mutations never wait
// on SQLite's busy handler; WAL mode keeps reads concurrent with writes.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Q runs queries against either the database or an open transaction.
type Q struct{ q querier }

type Store struct {
	Q
	db      *sql.DB
	writeMu sync.Mutex
}

const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	user_json TEXT NOT NULL DEFAULT 'null',
	sites_json TEXT NOT NULL DEFAULT '[]',
	active_site_id TEXT NOT NULL DEFAULT '',
	access_token TEXT NOT NULL DEFAULT '',
	refresh_token TEXT NOT NULL DEFAULT '',
	token_expires_at INTEGER NOT NULL DEFAULT 0,
	is_demo INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS boards (
	site_id TEXT NOT NULL,
	id INTEGER NOT NULL,
	name TEXT NOT NULL,
	type TEXT NOT NULL DEFAULT '',
	project_key TEXT NOT NULL DEFAULT '',
	project_name TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL DEFAULT 0,
	listed INTEGER NOT NULL DEFAULT 1,
	estimation_field TEXT NOT NULL DEFAULT '',
	cost_estimate_field TEXT NOT NULL DEFAULT '',
	filter_id INTEGER NOT NULL DEFAULT 0,
	columns_json TEXT,
	meta_json TEXT NOT NULL DEFAULT '{}',
	config_at INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (site_id, id)
);
CREATE TABLE IF NOT EXISTS sprints (
	site_id TEXT NOT NULL,
	board_id INTEGER NOT NULL,
	id INTEGER NOT NULL,
	name TEXT NOT NULL,
	state TEXT NOT NULL,
	start_date TEXT NOT NULL DEFAULT '',
	end_date TEXT NOT NULL DEFAULT '',
	goal TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (site_id, board_id, id)
);
CREATE TABLE IF NOT EXISTS issues (
	site_id TEXT NOT NULL,
	board_id INTEGER NOT NULL,
	key TEXT NOT NULL,
	id TEXT NOT NULL,
	sprint_id INTEGER,
	rank_index INTEGER NOT NULL DEFAULT 0,
	rank TEXT NOT NULL DEFAULT '',
	status_id TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT '',
	cost_estimate REAL,
	data TEXT NOT NULL,
	PRIMARY KEY (site_id, board_id, key)
);
CREATE INDEX IF NOT EXISTS issues_board_sprint_rank ON issues (site_id, board_id, sprint_id, rank_index);
CREATE INDEX IF NOT EXISTS issues_board_rank ON issues (site_id, board_id, rank_index);
CREATE INDEX IF NOT EXISTS issues_site_key ON issues (site_id, key);
CREATE TABLE IF NOT EXISTS users (
	site_id TEXT NOT NULL,
	board_id INTEGER NOT NULL,
	account_id TEXT NOT NULL,
	position INTEGER NOT NULL DEFAULT 0,
	data TEXT NOT NULL,
	PRIMARY KEY (site_id, board_id, account_id)
);
CREATE TABLE IF NOT EXISTS transitions_cache (
	site_id TEXT NOT NULL,
	issue_key TEXT NOT NULL,
	status_id TEXT NOT NULL,
	data TEXT NOT NULL,
	fetched_at INTEGER NOT NULL,
	PRIMARY KEY (site_id, issue_key)
);
CREATE TABLE IF NOT EXISTS sync_state (
	site_id TEXT NOT NULL,
	board_id INTEGER NOT NULL,
	status TEXT NOT NULL DEFAULT 'idle',
	last_synced_at INTEGER NOT NULL DEFAULT 0,
	last_full_sync_at INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (site_id, board_id)
);
CREATE TABLE IF NOT EXISTS outbox (
	id TEXT PRIMARY KEY,
	site_id TEXT NOT NULL,
	board_id INTEGER NOT NULL,
	kind TEXT NOT NULL,
	issue_keys TEXT NOT NULL DEFAULT '[]',
	payload TEXT NOT NULL DEFAULT '{}',
	status TEXT NOT NULL DEFAULT 'pending',
	error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS outbox_status ON outbox (status, created_at);
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
`

// Open opens (creating if needed) the SQLite database at path.
func Open(path string) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(ON)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	db.SetConnMaxIdleTime(0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrating schema: %w", err)
	}
	if err := migrateColumns(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrating columns: %w", err)
	}
	return &Store{Q: Q{db}, db: db}, nil
}

// addedColumns are columns introduced after a table was first created. Open
// adds any that an existing database is missing, keeping its rows.
var addedColumns = []struct{ table, column, def string }{
	{"boards", "cost_estimate_field", "TEXT NOT NULL DEFAULT ''"},
	{"issues", "cost_estimate", "REAL"},
}

func migrateColumns(ctx context.Context, db *sql.DB) error {
	for _, c := range addedColumns {
		has, err := hasColumn(ctx, db, c.table, c.column)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := db.ExecContext(ctx, "ALTER TABLE "+c.table+" ADD COLUMN "+c.column+" "+c.def); err != nil {
			return fmt.Errorf("adding %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

func hasColumn(ctx context.Context, db *sql.DB, table, column string) (bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) Close() error { return s.db.Close() }

// InTx runs fn in a single serialized write transaction.
func (s *Store) InTx(ctx context.Context, fn func(q *Q) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(&Q{tx}); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// write runs a single write through the serialized write path.
func (s *Store) write(ctx context.Context, fn func(q *Q) error) error { return s.InTx(ctx, fn) }

func nowMS() int64 { return time.Now().UnixMilli() }

func msTime(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func timeMS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
