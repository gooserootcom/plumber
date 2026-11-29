package store

import (
	"context"
	"database/sql"
	"time"
)

// Pipeline is a configured project.
type Pipeline struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Folder        string    `json:"folder"`
	RepoURL       string    `json:"repo_url"`
	Branch        string    `json:"branch"`
	ConfigSource  string    `json:"config_source"` // inline | repo
	ConfigPath    string    `json:"config_path"`
	Config        string    `json:"config"`
	Credential    string    `json:"credential"` // secret name for git auth
	WebhookSecret string    `json:"webhook_secret,omitempty"`
	Paused        bool      `json:"paused"`
	LastPollSHA   string    `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

const pipelineCols = `id,name,description,folder,repo_url,branch,config_source,config_path,config,credential,webhook_secret,paused,last_poll_sha,created_at,updated_at`

func scanPipeline(r interface{ Scan(...any) error }) (*Pipeline, error) {
	var p Pipeline
	err := r.Scan(&p.ID, &p.Name, &p.Description, &p.Folder, &p.RepoURL, &p.Branch, &p.ConfigSource, &p.ConfigPath, &p.Config,
		&p.Credential, &p.WebhookSecret, &p.Paused, &p.LastPollSHA, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &p, nil
}

// CreatePipeline inserts a pipeline.
func (s *Store) CreatePipeline(ctx context.Context, p *Pipeline) error {
	t := now()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO pipelines(name,description,folder,repo_url,branch,config_source,config_path,config,credential,webhook_secret,paused,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.Name, p.Description, p.Folder, p.RepoURL, p.Branch, p.ConfigSource, p.ConfigPath, p.Config, p.Credential, p.WebhookSecret, p.Paused, t, t)
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	p.CreatedAt, p.UpdatedAt = t, t
	return nil
}

// UpdatePipeline saves all editable fields.
func (s *Store) UpdatePipeline(ctx context.Context, p *Pipeline) error {
	p.UpdatedAt = now()
	_, err := s.DB.ExecContext(ctx, `UPDATE pipelines SET name=?,description=?,folder=?,repo_url=?,branch=?,config_source=?,config_path=?,config=?,credential=?,webhook_secret=?,paused=?,updated_at=? WHERE id=?`,
		p.Name, p.Description, p.Folder, p.RepoURL, p.Branch, p.ConfigSource, p.ConfigPath, p.Config, p.Credential, p.WebhookSecret, p.Paused, p.UpdatedAt, p.ID)
	return err
}

// SetPollSHA records the last polled commit.
func (s *Store) SetPollSHA(ctx context.Context, id int64, sha string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE pipelines SET last_poll_sha=? WHERE id=?`, sha, id)
	return err
}

// DeletePipeline removes a pipeline and its runs.
func (s *Store) DeletePipeline(ctx context.Context, id int64) error {
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM pipelines WHERE id=?`, id); err != nil {
		return err
	}
	// Pipeline-scoped secrets and variables have no FK; remove them explicitly.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM secrets WHERE pipeline_id=?`, id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM variables WHERE pipeline_id=?`, id)
	return err
}

// GetPipeline fetches by id.
func (s *Store) GetPipeline(ctx context.Context, id int64) (*Pipeline, error) {
	return scanPipeline(s.DB.QueryRowContext(ctx, `SELECT `+pipelineCols+` FROM pipelines WHERE id=?`, id))
}

// PipelineByName fetches by name.
func (s *Store) PipelineByName(ctx context.Context, name string) (*Pipeline, error) {
	return scanPipeline(s.DB.QueryRowContext(ctx, `SELECT `+pipelineCols+` FROM pipelines WHERE name=?`, name))
}

// ListPipelines returns all pipelines.
func (s *Store) ListPipelines(ctx context.Context) ([]*Pipeline, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+pipelineCols+` FROM pipelines ORDER BY folder, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Pipeline
	for rows.Next() {
		p, err := scanPipeline(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Favorites returns the pipeline ids starred by a user.
func (s *Store) Favorites(ctx context.Context, userID int64) (map[int64]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT pipeline_id FROM favorites WHERE user_id=?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetFavorite stars or unstars a pipeline.
func (s *Store) SetFavorite(ctx context.Context, userID, pipelineID int64, on bool) error {
	var err error
	if on {
		_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO favorites(user_id,pipeline_id) VALUES(?,?)`, userID, pipelineID)
	} else {
		_, err = s.DB.ExecContext(ctx, `DELETE FROM favorites WHERE user_id=? AND pipeline_id=?`, userID, pipelineID)
	}
	return err
}

// ---- runs ----

// Run statuses.
const (
	StatusPending   = "pending"
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusWaiting   = "waiting" // approval gate
	StatusSuccess   = "success"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusSkipped   = "skipped"
)

// Terminal reports whether a status is final.
func Terminal(s string) bool {
	return s == StatusSuccess || s == StatusFailed || s == StatusCancelled || s == StatusSkipped
}

// Run is one execution of a pipeline.
type Run struct {
	ID            int64             `json:"id"`
	PipelineID    int64             `json:"pipeline_id"`
	PipelineName  string            `json:"pipeline_name"`
	Number        int64             `json:"number"`
	Status        string            `json:"status"`
	Trigger       string            `json:"trigger"`
	Actor         string            `json:"actor"`
	Branch        string            `json:"branch"`
	Tag           string            `json:"tag"`
	CommitSHA     string            `json:"commit_sha"`
	CommitMessage string            `json:"commit_message"`
	Event         string            `json:"event"`
	Params        map[string]string `json:"params"`
	Config        string            `json:"config,omitempty"`
	Error         string            `json:"error"`
	CreatedAt     time.Time         `json:"created_at"`
	StartedAt     NullTime          `json:"started_at"`
	FinishedAt    NullTime          `json:"finished_at"`
}

const runCols = `r.id,r.pipeline_id,p.name,r.number,r.status,r.trigger,r.actor,r.branch,r.tag,r.commit_sha,r.commit_message,r.event,r.params,r.config,r.error,r.created_at,r.started_at,r.finished_at`

func scanRun(r interface{ Scan(...any) error }) (*Run, error) {
	var x Run
	var params string
	err := r.Scan(&x.ID, &x.PipelineID, &x.PipelineName, &x.Number, &x.Status, &x.Trigger, &x.Actor, &x.Branch, &x.Tag, &x.CommitSHA,
		&x.CommitMessage, &x.Event, &params, &x.Config, &x.Error, &x.CreatedAt, &x.StartedAt, &x.FinishedAt)
	if err != nil {
		return nil, notFound(err)
	}
	fromJSON(params, &x.Params)
	if x.Params == nil {
		x.Params = map[string]string{}
	}
	return &x, nil
}

// CreateRun allocates the next run number and inserts the run with its jobs atomically.
func (s *Store) CreateRun(ctx context.Context, r *Run, jobs []*Job) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `UPDATE pipelines SET next_number=next_number+1 WHERE id=? RETURNING next_number-1`, r.PipelineID).Scan(&r.Number); err != nil {
		return notFound(err)
	}
	r.CreatedAt = now()
	res, err := tx.ExecContext(ctx, `INSERT INTO runs(pipeline_id,number,status,trigger,actor,branch,tag,commit_sha,commit_message,event,params,config,error,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.PipelineID, r.Number, r.Status, r.Trigger, r.Actor, r.Branch, r.Tag, r.CommitSHA, r.CommitMessage,
		r.Event, jsonText(r.Params), r.Config, r.Error, r.CreatedAt)
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	for _, j := range jobs {
		j.RunID = r.ID
		if err := insertJob(ctx, tx, j); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetRun fetches a run by id.
func (s *Store) GetRun(ctx context.Context, id int64) (*Run, error) {
	return scanRun(s.DB.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs r JOIN pipelines p ON p.id=r.pipeline_id WHERE r.id=?`, id))
}

// RunByNumber fetches a run by pipeline and number.
func (s *Store) RunByNumber(ctx context.Context, pipelineID, number int64) (*Run, error) {
	return scanRun(s.DB.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs r JOIN pipelines p ON p.id=r.pipeline_id WHERE r.pipeline_id=? AND r.number=?`, pipelineID, number))
}

// RunFilter narrows ListRuns.
type RunFilter struct {
	PipelineID int64
	Status     []string
	Branch     string
	Limit      int
	BeforeID   int64
}

// ListRuns returns runs newest first, without the config snapshot.
func (s *Store) ListRuns(ctx context.Context, f RunFilter) ([]*Run, error) {
	q := `SELECT ` + runCols + ` FROM runs r JOIN pipelines p ON p.id=r.pipeline_id WHERE 1=1`
	var args []any
	if f.PipelineID > 0 {
		q += ` AND r.pipeline_id=?`
		args = append(args, f.PipelineID)
	}
	if len(f.Status) > 0 {
		q += ` AND r.status IN (` + placeholders(len(f.Status)) + `)`
		for _, st := range f.Status {
			args = append(args, st)
		}
	}
	if f.Branch != "" {
		q += ` AND r.branch=?`
		args = append(args, f.Branch)
	}
	if f.BeforeID > 0 {
		q += ` AND r.id<?`
		args = append(args, f.BeforeID)
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	q += ` ORDER BY r.id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		r.Config = ""
		out = append(out, r)
	}
	return out, rows.Err()
}

// LastRuns returns the latest run per pipeline.
func (s *Store) LastRuns(ctx context.Context) (map[int64]*Run, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+runCols+` FROM runs r JOIN pipelines p ON p.id=r.pipeline_id
		WHERE r.id IN (SELECT MAX(id) FROM runs GROUP BY pipeline_id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		r.Config = ""
		out[r.PipelineID] = r
	}
	return out, rows.Err()
}

// UpdateRunStatus sets status and timestamps.
func (s *Store) UpdateRunStatus(ctx context.Context, id int64, status, errMsg string) error {
	t := now()
	_, err := s.DB.ExecContext(ctx, `UPDATE runs SET status=?, error=CASE WHEN ?='' THEN error ELSE ? END,
		started_at=CASE WHEN started_at IS NULL AND ? IN ('running','waiting') THEN ? ELSE started_at END,
		finished_at=CASE WHEN ? IN ('success','failed','cancelled') THEN ? ELSE NULL END WHERE id=?`,
		status, errMsg, errMsg, status, t, status, t, id)
	return err
}

// ActiveRuns lists runs not yet finished.
func (s *Store) ActiveRuns(ctx context.Context) ([]*Run, error) {
	return s.ListRuns(ctx, RunFilter{Status: []string{StatusPending, StatusQueued, StatusRunning, StatusWaiting}, Limit: 500})
}

// PipelineStats summarises a pipeline's recent history.
type PipelineStats struct {
	Total       int     `json:"total"`
	Success     int     `json:"success"`
	Failed      int     `json:"failed"`
	SuccessRate float64 `json:"success_rate"`
	AvgSeconds  float64 `json:"avg_seconds"`
}

// Stats computes stats over the last n finished runs (pipelineID 0 = all).
func (s *Store) Stats(ctx context.Context, pipelineID int64, since time.Time) (PipelineStats, error) {
	var st PipelineStats
	var avg sql.NullFloat64
	q := `SELECT COUNT(*), COALESCE(SUM(status='success'),0), COALESCE(SUM(status='failed'),0),
		AVG(CASE WHEN started_at IS NOT NULL AND finished_at IS NOT NULL THEN (julianday(finished_at)-julianday(started_at))*86400 END)
		FROM runs WHERE status IN ('success','failed','cancelled') AND created_at >= ?`
	args := []any{since}
	if pipelineID > 0 {
		q += ` AND pipeline_id=?`
		args = append(args, pipelineID)
	}
	if err := s.DB.QueryRowContext(ctx, q, args...).Scan(&st.Total, &st.Success, &st.Failed, &avg); err != nil {
		return st, err
	}
	if st.Total > 0 {
		st.SuccessRate = float64(st.Success) / float64(st.Total)
	}
	st.AvgSeconds = avg.Float64
	return st, nil
}

// DayCount is a per-day run tally.
type DayCount struct {
	Day     string `json:"day"`
	Success int    `json:"success"`
	Failed  int    `json:"failed"`
	Other   int    `json:"other"`
}

// RunsPerDay tallies runs per day since a date.
func (s *Store) RunsPerDay(ctx context.Context, since time.Time) ([]DayCount, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT date(created_at), SUM(status='success'), SUM(status='failed'), SUM(status NOT IN ('success','failed'))
		FROM runs WHERE created_at >= ? GROUP BY date(created_at) ORDER BY 1`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayCount
	for rows.Next() {
		var d DayCount
		if err := rows.Scan(&d.Day, &d.Success, &d.Failed, &d.Other); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PruneRuns keeps the newest `keep` runs of each pipeline; returns deleted run ids.
func (s *Store) PruneRuns(ctx context.Context, keep int) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM runs r WHERE status IN ('success','failed','cancelled') AND
		(SELECT COUNT(*) FROM runs r2 WHERE r2.pipeline_id=r.pipeline_id AND r2.id > r.id) >= ?`, keep)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE id=?`, id); err != nil {
			return nil, err
		}
	}
	return ids, nil
}
