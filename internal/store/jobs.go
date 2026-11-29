package store

import (
	"context"
	"database/sql"
	"time"
)

// StepState tracks one step's progress inside a job.
type StepState struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	ExitCode   int        `json:"exit_code"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	LogOffset  int64      `json:"log_offset"`      // byte offset in the job log where this step begins
	Group      string     `json:"group,omitempty"` // parallel group the step belongs to ("" = runs on its own)
}

// Job is one scheduled unit (a pipeline job, or one matrix combination of it).
type Job struct {
	ID              int64             `json:"id"`
	RunID           int64             `json:"run_id"`
	Key             string            `json:"key"`    // unique within run, e.g. test[node=20]
	JobID           string            `json:"job_id"` // id in goose.yml
	Name            string            `json:"name"`
	Stage           string            `json:"stage"`
	Matrix          map[string]string `json:"matrix"`
	Needs           []string          `json:"needs"` // job ids (not keys)
	Status          string            `json:"status"`
	Labels          []string          `json:"labels"`
	AgentID         sql.NullInt64     `json:"-"`
	AgentName       string            `json:"agent_name"`
	Attempt         int               `json:"attempt"`
	MaxAttempts     int               `json:"max_attempts"`
	Spec            string            `json:"-"` // JSON-encoded pipeline.Job (pre-interpolation)
	Steps           []StepState       `json:"steps"`
	Error           string            `json:"error"`
	ApprovalMessage string            `json:"approval_message"`
	Approvers       []string          `json:"approvers"`
	ApprovedBy      string            `json:"approved_by"`
	AllowFailure    bool              `json:"allow_failure"`
	Outputs         map[string]string `json:"outputs"`
	LeaseExpires    NullTime          `json:"-"`
	CreatedAt       time.Time         `json:"created_at"`
	StartedAt       NullTime          `json:"started_at"`
	FinishedAt      NullTime          `json:"finished_at"`
}

const jobCols = `outputs,id,run_id,key,job_id,name,stage,matrix,needs,status,labels,agent_id,agent_name,attempt,max_attempts,spec,steps,error,approval_message,approvers,approved_by,allow_failure,lease_expires,created_at,started_at,finished_at`

func scanJob(r interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	var matrix, needs, labels, steps, approvers, outputs string
	err := r.Scan(&outputs, &j.ID, &j.RunID, &j.Key, &j.JobID, &j.Name, &j.Stage, &matrix, &needs, &j.Status, &labels, &j.AgentID, &j.AgentName,
		&j.Attempt, &j.MaxAttempts, &j.Spec, &steps, &j.Error, &j.ApprovalMessage, &approvers, &j.ApprovedBy, &j.AllowFailure,
		&j.LeaseExpires, &j.CreatedAt, &j.StartedAt, &j.FinishedAt)
	if err != nil {
		return nil, notFound(err)
	}
	fromJSON(matrix, &j.Matrix)
	fromJSON(needs, &j.Needs)
	fromJSON(labels, &j.Labels)
	fromJSON(steps, &j.Steps)
	fromJSON(approvers, &j.Approvers)
	fromJSON(outputs, &j.Outputs)
	if j.Steps == nil {
		j.Steps = []StepState{}
	}
	return &j, nil
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertJob(ctx context.Context, x execer, j *Job) error {
	if j.MaxAttempts < 1 {
		j.MaxAttempts = 1
	}
	if j.Attempt < 1 {
		j.Attempt = 1
	}
	j.CreatedAt = now()
	res, err := x.ExecContext(ctx, `INSERT INTO jobs(run_id,key,job_id,name,stage,matrix,needs,status,labels,attempt,max_attempts,spec,steps,approval_message,approvers,allow_failure,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.RunID, j.Key, j.JobID, j.Name, j.Stage, jsonText(j.Matrix), jsonText(j.Needs), j.Status, jsonText(j.Labels), j.Attempt, j.MaxAttempts,
		j.Spec, jsonText(j.Steps), j.ApprovalMessage, jsonText(j.Approvers), j.AllowFailure, j.CreatedAt)
	if err != nil {
		return err
	}
	j.ID, _ = res.LastInsertId()
	return nil
}

// GetJob fetches a job.
func (s *Store) GetJob(ctx context.Context, id int64) (*Job, error) {
	return scanJob(s.DB.QueryRowContext(ctx, `SELECT `+jobCols+` FROM jobs WHERE id=?`, id))
}

// RunJobs lists the jobs of a run in creation order.
func (s *Store) RunJobs(ctx context.Context, runID int64) ([]*Job, error) {
	return s.queryJobs(ctx, `SELECT `+jobCols+` FROM jobs WHERE run_id=? ORDER BY id`, runID)
}

// JobsByStatus lists jobs in the given status across runs.
func (s *Store) JobsByStatus(ctx context.Context, status string) ([]*Job, error) {
	return s.queryJobs(ctx, `SELECT `+jobCols+` FROM jobs WHERE status=? ORDER BY id`, status)
}

func (s *Store) queryJobs(ctx context.Context, q string, args ...any) ([]*Job, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// SetJobStatus moves a job to a status, recording timestamps and error.
func (s *Store) SetJobStatus(ctx context.Context, id int64, status, errMsg string) error {
	t := now()
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status=?, error=?,
		started_at=CASE WHEN ? IN ('running','waiting') THEN ? ELSE started_at END,
		finished_at=CASE WHEN ? IN ('success','failed','cancelled','skipped') THEN ? ELSE finished_at END,
		lease_expires=CASE WHEN ? IN ('success','failed','cancelled','skipped','queued') THEN NULL ELSE lease_expires END
		WHERE id=?`, status, errMsg, status, t, status, t, status, id)
	return err
}

// ExpireApproval fails a job still waiting at its approval gate. It reports
// false when someone approved or rejected it first.
func (s *Store) ExpireApproval(ctx context.Context, id int64, errMsg string) (bool, error) {
	t := now()
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status='failed', error=?, finished_at=? WHERE id=? AND status='waiting'`, errMsg, t, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// CompareAndSetJobStatus updates status only if it currently equals from.
func (s *Store) CompareAndSetJobStatus(ctx context.Context, id int64, from, to string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status=? WHERE id=? AND status=?`, to, id, from)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetJobSteps stores step progress.
func (s *Store) SetJobSteps(ctx context.Context, id int64, steps []StepState) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET steps=? WHERE id=?`, jsonText(steps), id)
	return err
}

// ApproveJob records the approver and queues the job.
func (s *Store) ApproveJob(ctx context.Context, id int64, by string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET approved_by=?, status='queued' WHERE id=? AND status='waiting'`, by, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetJobOutputs stores values a job exported via $GOOSE_OUTPUT.
func (s *Store) SetJobOutputs(ctx context.Context, id int64, out map[string]string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET outputs=? WHERE id=?`, jsonText(out), id)
	return err
}

// RequeueJob resets a job for another attempt.
func (s *Store) RequeueJob(ctx context.Context, id int64, attempt int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status='queued', attempt=?, agent_id=NULL, agent_name='', error='', steps='[]', started_at=NULL, finished_at=NULL, lease_expires=NULL WHERE id=?`, attempt, id)
	return err
}

// QueuedJobs lists queued jobs oldest first.
func (s *Store) QueuedJobs(ctx context.Context) ([]*Job, error) {
	return s.JobsByStatus(ctx, StatusQueued)
}

// ClaimJob atomically assigns a queued job to an agent.
func (s *Store) ClaimJob(ctx context.Context, jobID, agentID int64, agentName string, lease time.Duration) (bool, error) {
	t := now()
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status='running', agent_id=?, agent_name=?, started_at=?, lease_expires=? WHERE id=? AND status='queued'`,
		agentID, agentName, t, t.Add(lease), jobID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ExtendLease pushes a running job's lease forward (agent heartbeat).
func (s *Store) ExtendLease(ctx context.Context, jobID int64, lease time.Duration) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET lease_expires=? WHERE id=? AND status='running'`, now().Add(lease), jobID)
	return err
}

// ExpiredLeases returns running jobs whose agent stopped heart-beating.
func (s *Store) ExpiredLeases(ctx context.Context) ([]*Job, error) {
	return s.queryJobs(ctx, `SELECT `+jobCols+` FROM jobs WHERE status='running' AND lease_expires IS NOT NULL AND lease_expires < ?`, now())
}

// RunningJobsForAgent counts jobs an agent is executing.
func (s *Store) RunningJobsForAgent(ctx context.Context, agentID int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE agent_id=? AND status='running'`, agentID).Scan(&n)
	return n, err
}

// ---- artifacts ----

// Artifact is a file uploaded by a job.
type Artifact struct {
	ID        int64     `json:"id"`
	RunID     int64     `json:"run_id"`
	JobID     int64     `json:"job_id"`
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// AddArtifact records an uploaded artifact.
func (s *Store) AddArtifact(ctx context.Context, a *Artifact) error {
	a.CreatedAt = now()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO artifacts(run_id,job_id,path,size,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(run_id,job_id,path) DO UPDATE SET size=excluded.size, created_at=excluded.created_at`, a.RunID, a.JobID, a.Path, a.Size, a.CreatedAt)
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

// RunArtifacts lists artifacts of a run.
func (s *Store) RunArtifacts(ctx context.Context, runID int64) ([]Artifact, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,run_id,job_id,path,size,created_at FROM artifacts WHERE run_id=? ORDER BY path`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Artifact
	for rows.Next() {
		var a Artifact
		if err := rows.Scan(&a.ID, &a.RunID, &a.JobID, &a.Path, &a.Size, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetArtifact fetches an artifact.
func (s *Store) GetArtifact(ctx context.Context, id int64) (*Artifact, error) {
	var a Artifact
	err := s.DB.QueryRowContext(ctx, `SELECT id,run_id,job_id,path,size,created_at FROM artifacts WHERE id=?`, id).
		Scan(&a.ID, &a.RunID, &a.JobID, &a.Path, &a.Size, &a.CreatedAt)
	return &a, notFound(err)
}

// ---- test results ----

// TestCase is one parsed JUnit test case.
type TestCase struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	JobID      int64  `json:"job_id"`
	Suite      string `json:"suite"`
	Name       string `json:"name"`
	Status     string `json:"status"` // passed | failed | skipped
	DurationMS int64  `json:"duration_ms"`
	Message    string `json:"message"`
	// Quarantined: the test is quarantined for its pipeline, so a failure didn't fail the job.
	Quarantined bool `json:"quarantined"`
}

// AddTestCases stores parsed test results.
func (s *Store) AddTestCases(ctx context.Context, cases []TestCase) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range cases {
		if _, err := tx.ExecContext(ctx, `INSERT INTO test_results(run_id,job_id,suite,name,status,duration_ms,message,quarantined) VALUES(?,?,?,?,?,?,?,?)`,
			c.RunID, c.JobID, c.Suite, c.Name, c.Status, c.DurationMS, c.Message, c.Quarantined); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RunTests returns a run's test cases (failures first).
func (s *Store) RunTests(ctx context.Context, runID int64) ([]TestCase, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,run_id,job_id,suite,name,status,duration_ms,message,quarantined FROM test_results WHERE run_id=?
		ORDER BY CASE status WHEN 'failed' THEN 0 WHEN 'skipped' THEN 2 ELSE 1 END, suite, name`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TestCase
	for rows.Next() {
		var c TestCase
		if err := rows.Scan(&c.ID, &c.RunID, &c.JobID, &c.Suite, &c.Name, &c.Status, &c.DurationMS, &c.Message, &c.Quarantined); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ArtifactUsage returns the number and total size of stored artifacts.
func (s *Store) ArtifactUsage(ctx context.Context) (count int, bytes int64, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size),0) FROM artifacts`).Scan(&count, &bytes)
	return
}

// PruneArtifacts deletes artifact rows of finished runs that are older than before (when set),
// then the oldest ones until the total size is at most capBytes (when > 0). It returns the deleted
// rows so the caller can remove their files. Runs and logs are kept.
func (s *Store) PruneArtifacts(ctx context.Context, before time.Time, capBytes int64) ([]Artifact, error) {
	var total int64
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0) FROM artifacts`).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id,a.run_id,a.job_id,a.path,a.size,a.created_at FROM artifacts a
		JOIN runs r ON r.id=a.run_id WHERE r.status IN ('success','failed','cancelled') ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	var del []Artifact
	for rows.Next() {
		var a Artifact
		if err := rows.Scan(&a.ID, &a.RunID, &a.JobID, &a.Path, &a.Size, &a.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		old := !before.IsZero() && a.CreatedAt.Before(before)
		over := capBytes > 0 && total > capBytes
		if !old && !over {
			if before.IsZero() {
				break // oldest first: nothing later is over the cap either
			}
			continue
		}
		total -= a.Size
		del = append(del, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, a := range del {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM artifacts WHERE id=?`, a.ID); err != nil {
			return nil, err
		}
	}
	return del, nil
}
