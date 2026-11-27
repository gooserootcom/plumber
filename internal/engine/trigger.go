package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"goosecicd/internal/logs"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/scm"
	"goosecicd/internal/store"
)

// TriggerRequest starts a run.
type TriggerRequest struct {
	PipelineID int64             `json:"pipeline_id"`
	Trigger    string            `json:"trigger"` // manual api push tag pull_request cron poll upstream webhook rerun
	Actor      string            `json:"actor"`
	Branch     string            `json:"branch"`
	Tag        string            `json:"tag"`
	Commit     string            `json:"commit"`
	Message    string            `json:"message"`
	Event      string            `json:"event"`
	Params     map[string]string `json:"params"`
	Files      []string          `json:"files"`
	PRNumber   int               `json:"pr_number"`
	// Config overrides the pipeline config (used by rerun to replay the same spec).
	Config string `json:"-"`
}

// Trigger plans and enqueues a run. Config errors produce a failed run so they are visible.
func (e *Engine) Trigger(ctx context.Context, req TriggerRequest) (*store.Run, error) {
	p, err := e.Store.GetPipeline(ctx, req.PipelineID)
	if err != nil {
		return nil, err
	}
	if req.Branch == "" && req.Tag == "" {
		req.Branch = p.Branch
	}
	if req.Event == "" {
		req.Event = req.Trigger
	}
	run := &store.Run{PipelineID: p.ID, Status: store.StatusQueued, Trigger: req.Trigger, Actor: req.Actor, Branch: req.Branch,
		Tag: req.Tag, CommitSHA: req.Commit, CommitMessage: req.Message, Event: req.Event, Params: map[string]string{}}

	var spec *pipeline.Spec
	var src string
	if req.Config != "" {
		src = req.Config
		spec, err = pipeline.Parse([]byte(src))
	} else if p.ConfigSource == "repo" {
		cred, cerr := e.secretValue(ctx, p.ID, p.Credential)
		if cerr != nil {
			err = cerr
		} else {
			ref := req.Branch
			if req.Tag != "" {
				ref = "refs/tags/" + req.Tag
			}
			var b []byte
			var c scm.Commit
			b, c, err = scm.FetchFile(ctx, p.RepoURL, ref, req.Commit, p.ConfigPath, cred)
			src = string(b)
			if err == nil {
				if run.CommitSHA == "" {
					run.CommitSHA = c.SHA
				}
				if run.CommitMessage == "" {
					run.CommitMessage = c.Message
				}
				spec, err = pipeline.Parse(b)
			}
		}
	} else {
		src = p.Config
		spec, err = pipeline.Parse([]byte(src))
	}
	run.Config = src
	if err != nil {
		run.Status = store.StatusFailed
		run.Error = "configuration error: " + err.Error()
		if cerr := e.Store.CreateRun(ctx, run, nil); cerr != nil {
			return nil, cerr
		}
		_ = e.Store.UpdateRunStatus(ctx, run.ID, store.StatusFailed, run.Error)
		e.Logs.Publish(logs.Event{Type: "run", RunID: run.ID})
		e.reportStatus(run.ID)
		return run, nil
	}
	if req.Config == "" {
		e.specMu.Lock()
		e.specs[p.ID] = spec
		e.specMu.Unlock()
	}

	params, err := resolveParams(spec.Params, req.Params)
	if err != nil {
		return nil, err
	}
	run.Params = params

	jobs, err := plan(spec, run)
	if err != nil {
		return nil, err
	}
	if spec.CancelPrevious {
		e.cancelPrevious(ctx, p.ID, run.Branch, req.Actor)
	}
	if err := e.Store.CreateRun(ctx, run, jobs); err != nil {
		return nil, err
	}
	e.Logs.Publish(logs.Event{Type: "run", RunID: run.ID})
	e.reportStatus(run.ID)
	e.Kick()
	return run, nil
}

// Rerun replays a run with the same commit, params and config.
func (e *Engine) Rerun(ctx context.Context, runID int64, actor string) (*store.Run, error) {
	r, err := e.Store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	return e.Trigger(ctx, TriggerRequest{PipelineID: r.PipelineID, Trigger: "rerun", Actor: actor, Branch: r.Branch, Tag: r.Tag,
		Commit: r.CommitSHA, Message: r.CommitMessage, Event: r.Event, Params: r.Params, Config: r.Config})
}

func (e *Engine) cancelPrevious(ctx context.Context, pipelineID int64, branch, actor string) {
	runs, err := e.Store.ListRuns(ctx, store.RunFilter{PipelineID: pipelineID, Branch: branch,
		Status: []string{store.StatusQueued, store.StatusRunning, store.StatusWaiting}, Limit: 50})
	if err != nil {
		return
	}
	for _, r := range runs {
		_ = e.CancelRun(ctx, r.ID, "superseded by a newer run ("+actor+")")
	}
}

func resolveParams(defs []pipeline.Param, given map[string]string) (map[string]string, error) {
	out := map[string]string{}
	known := map[string]bool{}
	for _, d := range defs {
		known[d.Name] = true
		v, ok := given[d.Name]
		if !ok || v == "" {
			v = d.Default
		}
		switch d.Type {
		case "bool":
			if v == "" {
				v = "false"
			}
			if v != "true" && v != "false" {
				return nil, fmt.Errorf("parameter %s must be true or false", d.Name)
			}
		case "choice":
			if v == "" && len(d.Options) > 0 {
				v = d.Options[0]
			}
			okv := false
			for _, o := range d.Options {
				if o == v {
					okv = true
				}
			}
			if !okv {
				return nil, fmt.Errorf("parameter %s must be one of %s", d.Name, strings.Join(d.Options, ", "))
			}
		}
		if d.Required && v == "" {
			return nil, fmt.Errorf("parameter %s is required", d.Name)
		}
		out[d.Name] = v
	}
	// Undeclared params are passed through (API/webhook use).
	for k, v := range given {
		if !known[k] {
			out[k] = v
		}
	}
	return out, nil
}

// plan expands the spec into job rows (one per matrix combination).
func plan(spec *pipeline.Spec, run *store.Run) ([]*store.Job, error) {
	var out []*store.Job
	for _, id := range spec.Order() {
		j := spec.Jobs[id]
		combos := pipeline.MatrixCombos(j.Matrix)
		for _, combo := range combos {
			key := id
			name := firstNonEmpty(j.Name, id)
			if len(combo) > 0 {
				label := pipeline.ComboLabel(combo)
				key = id + " (" + label + ")"
				name = name + " (" + label + ")"
			}
			jc := *j
			jc.Matrix = nil
			b, err := json.Marshal(jc)
			if err != nil {
				return nil, err
			}
			labels := []string(j.RunsOn)
			if len(labels) == 0 {
				labels = spec.Defaults.RunsOn
			}
			retry := j.Retry
			if retry == 0 {
				retry = spec.Defaults.Retry
			}
			job := &store.Job{
				Key: key, JobID: id, Name: name, Stage: j.Stage, Matrix: combo, Needs: append([]string{}, j.Needs...),
				Status: store.StatusPending, Labels: labels, MaxAttempts: retry + 1, Spec: string(b), AllowFailure: j.AllowFail,
			}
			if job.Matrix == nil {
				job.Matrix = map[string]string{}
			}
			if j.Approval != nil {
				job.ApprovalMessage = firstNonEmpty(j.Approval.Message, "Approve "+name+"?")
				job.Approvers = j.Approval.Approvers
			}
			out = append(out, job)
		}
	}
	return out, nil
}

// MatchesEvent decides whether a webhook event should trigger a pipeline.
func MatchesEvent(spec *pipeline.Spec, ev *scm.Event) (bool, string) {
	on := spec.On
	switch ev.Kind {
	case "push":
		if on.Push == nil {
			return false, "push trigger not enabled"
		}
		if !pipeline.MatchAny(on.Push.Branches, ev.Branch) {
			return false, "branch " + ev.Branch + " filtered out"
		}
		if !pathsMatch(on.Push.Paths, ev.Files) {
			return false, "no changed path matched"
		}
		return true, ""
	case "tag":
		if on.Tag == nil {
			return false, "tag trigger not enabled"
		}
		if !pipeline.MatchAny(on.Tag.Branches, ev.Tag) {
			return false, "tag " + ev.Tag + " filtered out"
		}
		return true, ""
	case "pull_request":
		if on.PullRequest == nil {
			return false, "pull_request trigger not enabled"
		}
		switch ev.PRAction {
		case "", "opened", "synchronize", "reopened", "synchronized":
		default:
			return false, "pull request action " + ev.PRAction + " ignored"
		}
		if !pipeline.MatchAny(on.PullRequest.Branches, ev.Branch) {
			return false, "branch " + ev.Branch + " filtered out"
		}
		return true, ""
	}
	return false, "event " + ev.Kind + " ignored"
}

func pathsMatch(patterns, files []string) bool {
	if len(patterns) == 0 || len(files) == 0 {
		return true
	}
	for _, f := range files {
		if pipeline.MatchAny(patterns, f) {
			return true
		}
	}
	return false
}

// Vars builds the expression context for a job of a run.
func Vars(p *store.Pipeline, run *store.Run, jobs []*store.Job, j *store.Job) map[string]any {
	short := run.CommitSHA
	if len(short) > 8 {
		short = short[:8]
	}
	ref := "refs/heads/" + run.Branch
	if run.Tag != "" {
		ref = "refs/tags/" + run.Tag
	}
	needs := map[string]any{}
	if j != nil {
		for _, n := range j.Needs {
			needs[n] = needInfo(jobs, n)
		}
	}
	matrix := map[string]string{}
	if j != nil && j.Matrix != nil {
		matrix = j.Matrix
	}
	return map[string]any{
		"branch": run.Branch, "tag": run.Tag, "ref": ref, "event": run.Event, "trigger": run.Trigger, "actor": run.Actor,
		"commit":   map[string]string{"sha": run.CommitSHA, "short": short, "message": run.CommitMessage},
		"run":      map[string]string{"id": fmt.Sprint(run.ID), "number": fmt.Sprint(run.Number)},
		"pipeline": map[string]string{"id": fmt.Sprint(p.ID), "name": p.Name, "repo": p.RepoURL},
		"params":   run.Params,
		"matrix":   matrix,
		"needs":    needs,
	}
}

// needInfo aggregates the status/outputs of all matrix instances of a job id.
func needInfo(jobs []*store.Job, id string) map[string]any {
	status := store.StatusSuccess
	outputs := map[string]string{}
	var keys []string
	for _, x := range jobs {
		if x.JobID != id {
			continue
		}
		keys = append(keys, x.Key)
		switch x.Status {
		case store.StatusFailed:
			if !x.AllowFailure {
				status = store.StatusFailed
			}
		case store.StatusCancelled:
			if status != store.StatusFailed {
				status = store.StatusCancelled
			}
		case store.StatusSkipped:
			if status == store.StatusSuccess {
				status = store.StatusSkipped
			}
		}
		for k, v := range x.Outputs {
			outputs[k] = v
		}
	}
	sort.Strings(keys)
	return map[string]any{"status": status, "outputs": outputs, "result": status}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
