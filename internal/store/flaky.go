package store

import (
	"context"
	"time"
)

// QuarantinedTest is a test whose failures don't fail jobs of its pipeline.
type QuarantinedTest struct {
	Suite     string    `json:"suite"`
	Name      string    `json:"name"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// TestKey identifies a test across runs.
func TestKey(suite, name string) string { return suite + "::" + name }

// Quarantine adds (or updates) a quarantined test.
func (s *Store) Quarantine(ctx context.Context, pipelineID int64, q QuarantinedTest) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO test_quarantine(pipeline_id,suite,name,reason,created_by,created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(pipeline_id,suite,name) DO UPDATE SET reason=excluded.reason, created_by=excluded.created_by, created_at=excluded.created_at`,
		pipelineID, q.Suite, q.Name, q.Reason, q.CreatedBy, now())
	return err
}

// Unquarantine releases a test. It reports whether one was removed.
func (s *Store) Unquarantine(ctx context.Context, pipelineID int64, suite, name string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM test_quarantine WHERE pipeline_id=? AND suite=? AND name=?`, pipelineID, suite, name)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// QuarantinedTests lists a pipeline's quarantined tests.
func (s *Store) QuarantinedTests(ctx context.Context, pipelineID int64) ([]QuarantinedTest, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT suite,name,reason,created_by,created_at FROM test_quarantine WHERE pipeline_id=? ORDER BY suite,name`, pipelineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QuarantinedTest{}
	for rows.Next() {
		var q QuarantinedTest
		if err := rows.Scan(&q.Suite, &q.Name, &q.Reason, &q.CreatedBy, &q.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// TestOutcome is one test result with the run context needed for flakiness analysis.
type TestOutcome struct {
	Suite      string
	Name       string
	Status     string
	Message    string
	DurationMS int64
	JobKey     string // includes the matrix combination
	RunID      int64
	RunNumber  int64
	Commit     string
	Branch     string
	At         time.Time
}

// TestHistory returns the results of a pipeline's most recent `runs` runs, oldest first.
func (s *Store) TestHistory(ctx context.Context, pipelineID int64, runs int) ([]TestOutcome, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT t.suite, t.name, t.status, t.message, t.duration_ms, j.key, r.id, r.number, r.commit_sha, r.branch, r.created_at
		FROM test_results t
		JOIN runs r ON r.id = t.run_id
		JOIN jobs j ON j.id = t.job_id
		WHERE r.pipeline_id = ? AND r.id IN (SELECT id FROM runs WHERE pipeline_id = ? ORDER BY id DESC LIMIT ?)
		ORDER BY r.id, t.id`, pipelineID, pipelineID, runs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TestOutcome
	for rows.Next() {
		var o TestOutcome
		if err := rows.Scan(&o.Suite, &o.Name, &o.Status, &o.Message, &o.DurationMS, &o.JobKey, &o.RunID, &o.RunNumber, &o.Commit, &o.Branch, &o.At); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
