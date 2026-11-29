// Package store persists Plumber state in SQLite (pure Go driver, no CGO).
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the database handle.
type Store struct{ DB *sql.DB }

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(15000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate&_time_format=sqlite", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

var migrations = []string{
	`CREATE TABLE users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL UNIQUE,
		display_name TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		password_hash TEXT NOT NULL,
		role TEXT NOT NULL DEFAULT 'developer',
		disabled INTEGER NOT NULL DEFAULT 0,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at TIMESTAMP NOT NULL
	);
	CREATE TABLE api_tokens (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		token_hash TEXT NOT NULL UNIQUE,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		last_used TIMESTAMP
	);
	CREATE TABLE pipelines (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		description TEXT NOT NULL DEFAULT '',
		folder TEXT NOT NULL DEFAULT '',
		repo_url TEXT NOT NULL DEFAULT '',
		branch TEXT NOT NULL DEFAULT 'main',
		config_source TEXT NOT NULL DEFAULT 'inline',
		config_path TEXT NOT NULL DEFAULT '.plumber/plumber.yml',
		config TEXT NOT NULL DEFAULT '',
		credential TEXT NOT NULL DEFAULT '',
		webhook_secret TEXT NOT NULL DEFAULT '',
		paused INTEGER NOT NULL DEFAULT 0,
		last_poll_sha TEXT NOT NULL DEFAULT '',
		next_number INTEGER NOT NULL DEFAULT 1,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		pipeline_id INTEGER NOT NULL REFERENCES pipelines(id) ON DELETE CASCADE,
		number INTEGER NOT NULL,
		status TEXT NOT NULL,
		trigger TEXT NOT NULL,
		actor TEXT NOT NULL DEFAULT '',
		branch TEXT NOT NULL DEFAULT '',
		tag TEXT NOT NULL DEFAULT '',
		commit_sha TEXT NOT NULL DEFAULT '',
		commit_message TEXT NOT NULL DEFAULT '',
		event TEXT NOT NULL DEFAULT '',
		params TEXT NOT NULL DEFAULT '{}',
		config TEXT NOT NULL DEFAULT '',
		error TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP,
		finished_at TIMESTAMP,
		UNIQUE(pipeline_id, number)
	);
	CREATE INDEX runs_status ON runs(status);
	CREATE TABLE jobs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
		key TEXT NOT NULL,
		job_id TEXT NOT NULL,
		name TEXT NOT NULL,
		stage TEXT NOT NULL DEFAULT '',
		matrix TEXT NOT NULL DEFAULT '{}',
		needs TEXT NOT NULL DEFAULT '[]',
		status TEXT NOT NULL,
		labels TEXT NOT NULL DEFAULT '[]',
		agent_id INTEGER,
		agent_name TEXT NOT NULL DEFAULT '',
		attempt INTEGER NOT NULL DEFAULT 1,
		max_attempts INTEGER NOT NULL DEFAULT 1,
		spec TEXT NOT NULL DEFAULT '{}',
		steps TEXT NOT NULL DEFAULT '[]',
		error TEXT NOT NULL DEFAULT '',
		approval_message TEXT NOT NULL DEFAULT '',
		approvers TEXT NOT NULL DEFAULT '[]',
		approved_by TEXT NOT NULL DEFAULT '',
		allow_failure INTEGER NOT NULL DEFAULT 0,
		lease_expires TIMESTAMP,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP,
		finished_at TIMESTAMP,
		UNIQUE(run_id, key)
	);
	CREATE INDEX jobs_status ON jobs(status);
	CREATE TABLE agents (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		labels TEXT NOT NULL DEFAULT '[]',
		token_hash TEXT NOT NULL DEFAULT '',
		capacity INTEGER NOT NULL DEFAULT 2,
		builtin INTEGER NOT NULL DEFAULT 0,
		disabled INTEGER NOT NULL DEFAULT 0,
		version TEXT NOT NULL DEFAULT '',
		os TEXT NOT NULL DEFAULT '',
		arch TEXT NOT NULL DEFAULT '',
		executors TEXT NOT NULL DEFAULT '[]',
		last_seen TIMESTAMP,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE secrets (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		pipeline_id INTEGER NOT NULL DEFAULT 0,
		value_enc TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		updated_by TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(name, pipeline_id)
	);
	CREATE TABLE artifacts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
		job_id INTEGER NOT NULL,
		path TEXT NOT NULL,
		size INTEGER NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(run_id, job_id, path)
	);
	CREATE TABLE plugins (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		description TEXT NOT NULL DEFAULT '',
		manifest TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	CREATE TABLE audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		actor TEXT NOT NULL,
		action TEXT NOT NULL,
		target TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	);`,
	`CREATE TABLE test_results (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
		job_id INTEGER NOT NULL,
		suite TEXT NOT NULL,
		name TEXT NOT NULL,
		status TEXT NOT NULL,
		duration_ms INTEGER NOT NULL DEFAULT 0,
		message TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX test_results_run ON test_results(run_id);
	CREATE TABLE favorites (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		pipeline_id INTEGER NOT NULL REFERENCES pipelines(id) ON DELETE CASCADE,
		PRIMARY KEY(user_id, pipeline_id)
	);
	ALTER TABLE jobs ADD COLUMN outputs TEXT NOT NULL DEFAULT '{}';`,
	// external secret managers: provider = vault|aws|gcp, ref = provider path
	`ALTER TABLE secrets ADD COLUMN provider TEXT NOT NULL DEFAULT '';
	ALTER TABLE secrets ADD COLUMN ref TEXT NOT NULL DEFAULT '';`,
	// schedules: when each cron entry last fired, for catch-up after downtime
	`CREATE TABLE schedule_runs (
		pipeline_id INTEGER NOT NULL REFERENCES pipelines(id) ON DELETE CASCADE,
		key TEXT NOT NULL,
		last_run TIMESTAMP NOT NULL,
		fired INTEGER NOT NULL DEFAULT 1, -- 0 = only a catch-up baseline, no run yet
		PRIMARY KEY(pipeline_id, key)
	);`,
	// flaky tests: quarantined tests still run but their failures don't fail the job
	`ALTER TABLE test_results ADD COLUMN quarantined INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX test_results_job ON test_results(job_id);
	CREATE TABLE test_quarantine (
		pipeline_id INTEGER NOT NULL REFERENCES pipelines(id) ON DELETE CASCADE,
		suite TEXT NOT NULL,
		name TEXT NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		created_by TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL,
		PRIMARY KEY(pipeline_id, suite, name)
	);`,
	// plain (non-secret) configuration variables, read as ${{ vars.NAME }}
	`CREATE TABLE variables (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		pipeline_id INTEGER NOT NULL DEFAULT 0,
		value TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		updated_by TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(name, pipeline_id)
	);`,
}

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_version (v INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(v),0) FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(v) VALUES (?)`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---- helpers ----

// NullTime handles nullable timestamps and serialises as null or RFC3339.
type NullTime struct{ sql.NullTime }

func (t NullTime) MarshalJSON() ([]byte, error) {
	if !t.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(t.Time.UTC())
}

func (t *NullTime) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*t = NullTime{}
		return nil
	}
	t.Valid = true
	return json.Unmarshal(b, &t.Time)
}

// Ptr returns a pointer or nil.
func (t NullTime) Ptr() *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func now() time.Time { return time.Now().UTC() }

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func fromJSON(s string, v any) { _ = json.Unmarshal([]byte(s), v) }

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// Setting reads a settings key ("" if absent).
func (s *Store) Setting(ctx context.Context, key string) string {
	var v string
	_ = s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	return v
}

// SetSetting writes a settings key.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// DeleteSetting removes a settings key.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, key)
	return err
}

// Settings returns all keys with the given prefix.
func (s *Store) Settings(ctx context.Context, prefix string) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT key, value FROM settings WHERE key LIKE ?`, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ---- audit ----

// AuditEntry is a recorded administrative action.
type AuditEntry struct {
	ID        int64     `json:"id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// Audit records an action; failures are ignored.
func (s *Store) Audit(ctx context.Context, actor, action, target, detail string) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO audit(actor,action,target,detail,created_at) VALUES(?,?,?,?,?)`, actor, action, target, detail, now())
}

// ListAudit returns recent audit entries.
func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,actor,action,target,detail,created_at FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.ID, &a.Actor, &a.Action, &a.Target, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
