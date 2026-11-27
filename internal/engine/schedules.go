package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

// catchUpMu serialises catch-up checks so a missed slot fires once even when
// specs are refreshed concurrently.
var catchUpMu sync.Mutex

// scheduleKey identifies a cron entry across restarts; changing the expression
// or timezone starts a new history.
func scheduleKey(i int, expr string) string { return fmt.Sprintf("cron/%d/%s", i, expr) }

// addSchedules registers a pipeline's cron entries and poll trigger. The caller holds cronMu.
func (e *Engine) addSchedules(p *store.Pipeline, spec *pipeline.Spec) {
	pid := p.ID
	for i, c := range spec.On.Cron {
		c := c
		expr := c.Expr(spec.On.Timezone)
		sched, err := pipeline.CronParser.Parse(expr)
		if err != nil {
			e.Log.Warn("invalid cron", "pipeline", p.Name, "expr", expr, "err", err)
			continue
		}
		key := scheduleKey(i, expr)
		id := e.cron.Schedule(sched, cron.FuncJob(func() { e.fireSchedule(pid, key, c, false) }))
		e.cronIDs[pid] = append(e.cronIDs[pid], id)
		if c.CatchUp {
			go e.catchUp(pid, key, c, sched)
		}
	}
	if spec.On.Poll != "" {
		expr, err := pipeline.PollExpr(spec.On.Poll)
		if err != nil {
			e.Log.Warn("invalid poll", "pipeline", p.Name, "poll", spec.On.Poll, "err", err)
			return
		}
		if id, err := e.cron.AddFunc(expr, func() { e.poll(pid) }); err == nil {
			e.cronIDs[pid] = append(e.cronIDs[pid], id)
		}
	}
}

// fireSchedule records the firing and starts a run.
func (e *Engine) fireSchedule(pid int64, key string, c pipeline.CronEntry, missed bool) {
	ctx := context.Background()
	if err := e.Store.SetScheduleRun(ctx, pid, key, time.Now(), true); err != nil {
		e.Log.Warn("record schedule", "pipeline", pid, "err", err)
	}
	pl, err := e.Store.GetPipeline(ctx, pid)
	if err != nil || pl.Paused {
		return
	}
	actor := "cron"
	if missed {
		actor = "cron (missed run)"
	}
	params := make(map[string]string, len(c.Params))
	for k, v := range c.Params {
		params[k] = v
	}
	if _, err := e.Trigger(ctx, TriggerRequest{PipelineID: pid, Trigger: "cron", Actor: actor, Event: "cron",
		Branch: firstNonEmpty(c.Branch, pl.Branch), Params: params}); err != nil {
		e.Log.Warn("cron trigger", "pipeline", pl.Name, "err", err)
	}
}

// catchUp runs a schedule once if a slot passed while the server was down.
// The first time a schedule is seen it only records a baseline.
func (e *Engine) catchUp(pid int64, key string, c pipeline.CronEntry, sched cron.Schedule) {
	catchUpMu.Lock()
	defer catchUpMu.Unlock()
	ctx := context.Background()
	last, _, ok, err := e.Store.ScheduleRun(ctx, pid, key)
	if err != nil {
		return
	}
	now := time.Now()
	if !ok {
		_ = e.Store.SetScheduleRun(ctx, pid, key, now, false)
		return
	}
	missed := sched.Next(last)
	if missed.After(now) {
		return
	}
	e.Log.Info("running missed schedule", "pipeline", pid, "schedule", c.Schedule, "missed", missed)
	e.fireSchedule(pid, key, c, true)
}

// ScheduleInfo describes a cron entry for the UI.
type ScheduleInfo struct {
	Schedule string            `json:"schedule"`
	Timezone string            `json:"timezone"`
	Branch   string            `json:"branch,omitempty"`
	Params   map[string]string `json:"params,omitempty"`
	CatchUp  bool              `json:"catch_up"`
	Next     []time.Time       `json:"next"`
	LastRun  *time.Time        `json:"last_run,omitempty"`       // last real firing
	Since    *time.Time        `json:"tracking_since,omitempty"` // catch-up baseline when it has not fired yet
	Error    string            `json:"error,omitempty"`
}

// Schedules lists a pipeline's cron entries with their next fire times.
func (e *Engine) Schedules(ctx context.Context, pid int64) []ScheduleInfo {
	spec := e.Spec(pid)
	out := []ScheduleInfo{}
	if spec == nil {
		return out
	}
	now := time.Now()
	for i, c := range spec.On.Cron {
		tz := firstNonEmpty(c.Timezone, spec.On.Timezone, time.Local.String())
		info := ScheduleInfo{Schedule: c.Schedule, Timezone: tz, Branch: c.Branch, Params: c.Params, CatchUp: c.CatchUp}
		next, err := c.Next(spec.On.Timezone, now, 3)
		if err != nil {
			info.Error = err.Error()
		}
		info.Next = next
		if t, fired, ok, _ := e.Store.ScheduleRun(ctx, pid, scheduleKey(i, c.Expr(spec.On.Timezone))); ok {
			if fired {
				info.LastRun = &t
			} else {
				info.Since = &t
			}
		}
		out = append(out, info)
	}
	return out
}
