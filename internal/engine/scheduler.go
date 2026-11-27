package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"goosecicd/internal/logs"
	"goosecicd/internal/notify"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

// Evaluate advances every active run: resolves dependencies, evaluates `if:`,
// opens approval gates, queues ready jobs and finalises finished runs.
func (e *Engine) Evaluate(ctx context.Context) {
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	runs, err := e.Store.ActiveRuns(ctx)
	if err != nil {
		e.Log.Warn("evaluate", "err", err)
		return
	}
	// Oldest first so concurrency slots go to earlier runs.
	for i, j := 0, len(runs)-1; i < j; i, j = i+1, j-1 {
		runs[i], runs[j] = runs[j], runs[i]
	}
	active := map[int64]int{}
	for _, r := range runs {
		if r.Status == store.StatusRunning || r.Status == store.StatusWaiting {
			active[r.PipelineID]++
		}
	}
	queued := false
	for _, r := range runs {
		if r.Status == store.StatusQueued {
			spec := e.runSpec(ctx, r)
			if spec != nil && spec.Concurrency > 0 && active[r.PipelineID] >= spec.Concurrency {
				continue // wait for a slot
			}
			active[r.PipelineID]++
		}
		q, err := e.evaluateRun(ctx, r)
		if err != nil {
			e.Log.Warn("evaluate run", "run", r.ID, "err", err)
		}
		queued = queued || q
	}
	if queued {
		e.notifyWork()
	}
}

func (e *Engine) runSpec(ctx context.Context, r *store.Run) *pipeline.Spec {
	full, err := e.Store.GetRun(ctx, r.ID)
	if err != nil {
		return nil
	}
	spec, err := pipeline.Parse([]byte(full.Config))
	if err != nil {
		return nil
	}
	return spec
}

func (e *Engine) evaluateRun(ctx context.Context, r *store.Run) (queued bool, err error) {
	jobs, err := e.Store.RunJobs(ctx, r.ID)
	if err != nil {
		return false, err
	}
	p, err := e.Store.GetPipeline(ctx, r.PipelineID)
	if err != nil {
		return false, err
	}
	byID := map[string][]*store.Job{}
	for _, j := range jobs {
		byID[j.JobID] = append(byID[j.JobID], j)
	}
	changed := false
	for _, j := range jobs {
		if j.Status != store.StatusPending {
			continue
		}
		ready, depStatus, allOK := true, "success", true
		for _, n := range j.Needs {
			for _, d := range byID[n] {
				if !store.Terminal(d.Status) {
					ready = false
					break
				}
				switch d.Status {
				case store.StatusFailed:
					if !d.AllowFailure {
						depStatus, allOK = "failure", false
					}
				case store.StatusCancelled:
					if depStatus != "failure" {
						depStatus = "cancelled"
					}
					allOK = false
				case store.StatusSkipped:
					allOK = false
				}
			}
			if !ready {
				break
			}
		}
		if !ready {
			continue
		}
		var spec pipeline.Job
		_ = jsonUnmarshal(j.Spec, &spec)
		vars := Vars(p, r, jobs, j)
		vars["status"] = depStatus
		run := allOK
		if spec.If != "" {
			ok, err := pipeline.EvalBool(spec.If, &pipeline.Context{Vars: vars})
			if err != nil {
				e.Logs.Append(j.ID, []byte(fmt.Sprintf("\x1b[31m✖ invalid if: %v\x1b[0m\n", err)))
				_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusFailed, "invalid if: "+err.Error())
				changed = true
				continue
			}
			if pipeline.HasStatusFunc(spec.If) {
				run = ok
			} else {
				run = ok && allOK
			}
		}
		switch {
		case !run:
			reason := "condition not met"
			if !allOK && spec.If == "" {
				reason = "a required job did not succeed"
			}
			_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusSkipped, reason)
		case j.ApprovalMessage != "" && j.ApprovedBy == "":
			_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusWaiting, "")
		default:
			_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusQueued, "")
			queued = true
		}
		changed = true
	}
	if changed {
		if jobs, err = e.Store.RunJobs(ctx, r.ID); err != nil {
			return queued, err
		}
		e.Logs.Publish(logs.Event{Type: "run", RunID: r.ID})
	}
	return queued, e.updateRunStatus(ctx, r, jobs)
}

func (e *Engine) updateRunStatus(ctx context.Context, r *store.Run, jobs []*store.Job) error {
	if r.Status == store.StatusCancelled {
		return nil
	}
	counts := map[string]int{}
	failed := false
	for _, j := range jobs {
		counts[j.Status]++
		if j.Status == store.StatusFailed && !j.AllowFailure {
			failed = true
		}
	}
	var status string
	switch {
	case counts[store.StatusRunning] > 0 || counts[store.StatusQueued] > 0:
		status = store.StatusRunning
	case counts[store.StatusWaiting] > 0:
		status = store.StatusWaiting
	case counts[store.StatusPending] > 0:
		status = store.StatusRunning
	case failed:
		status = store.StatusFailed
	case counts[store.StatusCancelled] > 0:
		status = store.StatusCancelled
	default:
		status = store.StatusSuccess
	}
	if len(jobs) == 0 {
		status = store.StatusFailed
	}
	if status == r.Status {
		return nil
	}
	errMsg := ""
	if status == store.StatusFailed {
		for _, j := range jobs {
			if j.Status == store.StatusFailed && !j.AllowFailure {
				errMsg = fmt.Sprintf("%s: %s", j.Name, firstNonEmpty(j.Error, "failed"))
				break
			}
		}
	}
	if err := e.Store.UpdateRunStatus(ctx, r.ID, status, errMsg); err != nil {
		return err
	}
	e.Logs.Publish(logs.Event{Type: "run", RunID: r.ID, Data: status})
	if store.Terminal(status) {
		go e.finished(context.WithoutCancel(ctx), r.ID)
	}
	return nil
}

// CancelRun cancels a run; running jobs are stopped through their heartbeats.
func (e *Engine) CancelRun(ctx context.Context, runID int64, actor string) error {
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	r, err := e.Store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if store.Terminal(r.Status) {
		return fmt.Errorf("run already finished")
	}
	jobs, err := e.Store.RunJobs(ctx, runID)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		switch j.Status {
		case store.StatusPending, store.StatusQueued, store.StatusWaiting:
			_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusCancelled, "cancelled by "+actor)
		}
	}
	if err := e.Store.UpdateRunStatus(ctx, runID, store.StatusCancelled, "cancelled by "+actor); err != nil {
		return err
	}
	e.Logs.Publish(logs.Event{Type: "run", RunID: runID})
	go e.finished(context.WithoutCancel(ctx), runID)
	return nil
}

// Approve releases (or rejects) a job waiting at an approval gate.
func (e *Engine) Approve(ctx context.Context, jobID int64, u *store.User, approve bool, comment string) error {
	j, err := e.Store.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	if j.Status != store.StatusWaiting {
		return fmt.Errorf("job is not waiting for approval")
	}
	if !CanApprove(j.Approvers, u) {
		return fmt.Errorf("you are not an approver for this job (approvers: %s)", strings.Join(j.Approvers, ", "))
	}
	note := ""
	if comment != "" {
		note = ": " + comment
	}
	if approve {
		ok, err := e.Store.ApproveJob(ctx, jobID, u.Username)
		if err != nil || !ok {
			return fmt.Errorf("approval failed")
		}
		e.Logs.Append(jobID, []byte(fmt.Sprintf("\x1b[32m✔ Approved by %s%s\x1b[0m\n", u.Username, note)))
		e.notifyWork()
	} else {
		_ = e.Store.SetJobStatus(ctx, jobID, store.StatusFailed, "rejected by "+u.Username+note)
		e.Logs.Append(jobID, []byte(fmt.Sprintf("\x1b[31m✖ Rejected by %s%s\x1b[0m\n", u.Username, note)))
		e.Logs.Close(jobID)
	}
	e.Logs.Publish(logs.Event{Type: "job", RunID: j.RunID, JobID: jobID})
	e.Kick()
	return nil
}

// CanApprove checks approvers (usernames or roles; empty = developer and above).
func CanApprove(approvers []string, u *store.User) bool {
	if u.Role == store.RoleAdmin {
		return true
	}
	if len(approvers) == 0 {
		return store.RoleRank(u.Role) >= store.RoleRank(store.RoleDeveloper)
	}
	for _, a := range approvers {
		a = strings.TrimSpace(a)
		if a == u.Username || a == u.Role || (store.RoleRank(a) > 0 && store.RoleRank(u.Role) >= store.RoleRank(a)) {
			return true
		}
	}
	return false
}

// finished runs post-run actions: notifications and upstream triggers.
func (e *Engine) finished(ctx context.Context, runID int64) {
	r, err := e.Store.GetRun(ctx, runID)
	if err != nil {
		return
	}
	e.upstreamFinished(ctx, r)
	spec, err := pipeline.Parse([]byte(r.Config))
	if err != nil || len(spec.Notify) == 0 {
		return
	}
	prev := ""
	if older, err := e.Store.ListRuns(ctx, store.RunFilter{PipelineID: r.PipelineID, BeforeID: r.ID, Status: []string{store.StatusSuccess, store.StatusFailed}, Limit: 1}); err == nil && len(older) > 0 {
		prev = older[0].Status
	}
	var dur time.Duration
	if r.StartedAt.Valid && r.FinishedAt.Valid {
		dur = r.FinishedAt.Time.Sub(r.StartedAt.Time)
	}
	msg := notify.Message{Pipeline: r.PipelineName, Number: r.Number, Status: r.Status, Previous: prev, Branch: r.Branch,
		Commit: r.CommitSHA, Message: r.CommitMessage, Trigger: r.Trigger, Actor: r.Actor, Duration: dur, Error: r.Error,
		URL: fmt.Sprintf("%s/runs/%d", e.ServerURL(), r.ID)}
	sec, _ := e.Secrets(ctx, r.PipelineID)
	ectx := &pipeline.Context{Vars: map[string]any{"secrets": sec, "params": r.Params, "branch": r.Branch}}
	for _, n := range spec.Notify {
		if !notify.ShouldSend(n.On, r.Status, prev) {
			continue
		}
		var err error
		switch {
		case n.Slack != "":
			url, _ := pipeline.Interpolate(n.Slack, ectx)
			err = notify.Slack(ctx, url, msg)
		case n.Webhook != "":
			url, _ := pipeline.Interpolate(n.Webhook, ectx)
			err = notify.Webhook(ctx, url, msg)
		case len(n.Email) > 0:
			s, _ := e.Store.Settings(ctx, "smtp.")
			pass := s["smtp.password"]
			if pass != "" {
				pass, _ = e.Box.Open(pass)
			}
			err = notify.Email(notify.SMTP{Host: s["smtp.host"], Port: s["smtp.port"], User: s["smtp.user"], Password: pass, From: s["smtp.from"]}, n.Email, msg)
		}
		if err != nil {
			e.Log.Warn("notification failed", "run", r.ID, "err", err)
			e.Store.Audit(ctx, "system", "notify.failed", fmt.Sprintf("%s #%d", r.PipelineName, r.Number), err.Error())
		}
	}
}
