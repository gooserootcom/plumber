package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ScheduleRun returns when a pipeline's schedule (identified by key) was last
// recorded, and whether that record is a real firing (false = only a baseline).
func (s *Store) ScheduleRun(ctx context.Context, pipelineID int64, key string) (t time.Time, fired, ok bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT last_run, fired FROM schedule_runs WHERE pipeline_id=? AND key=?`, pipelineID, key).Scan(&t, &fired)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, false, nil
	}
	return t, fired, err == nil, err
}

// SetScheduleRun records that a schedule fired at t (fired=false records a catch-up baseline).
func (s *Store) SetScheduleRun(ctx context.Context, pipelineID int64, key string, t time.Time, fired bool) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO schedule_runs(pipeline_id,key,last_run,fired) VALUES(?,?,?,?)
		ON CONFLICT(pipeline_id,key) DO UPDATE SET last_run=excluded.last_run, fired=excluded.fired`, pipelineID, key, t.UTC(), fired)
	return err
}
