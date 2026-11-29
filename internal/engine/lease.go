package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"goosecicd/internal/jenkins"
	"goosecicd/internal/logs"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/runner"
	"goosecicd/internal/store"
)

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// ErrForbidden is returned when an agent touches a job it does not own.
var ErrForbidden = errors.New("job is not assigned to this agent")

// labelsMatch reports whether an agent can run a job.
func labelsMatch(job, agent []string, agentName string) bool {
	have := map[string]bool{agentName: true}
	for _, l := range agent {
		have[l] = true
	}
	for _, l := range job {
		if !have[l] {
			return false
		}
	}
	return true
}

// Lease hands the oldest matching queued job to an agent, or nil if none.
func (e *Engine) Lease(ctx context.Context, agent *store.Agent) (*runner.Assignment, error) {
	if agent.Disabled {
		return nil, nil
	}
	running, err := e.Store.RunningJobsForAgent(ctx, agent.ID)
	if err != nil {
		return nil, err
	}
	if running >= agent.Capacity {
		return nil, nil
	}
	jobs, err := e.Store.QueuedJobs(ctx)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if !labelsMatch(j.Labels, agent.Labels, agent.Name) {
			continue
		}
		ok, err := e.Store.ClaimJob(ctx, j.ID, agent.ID, agent.Name, LeaseDuration)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue // another agent won
		}
		a, err := e.assignment(ctx, j, agent)
		if err != nil {
			e.Logs.Append(j.ID, []byte("\x1b[31m✖ "+err.Error()+"\x1b[0m\n"))
			_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusFailed, err.Error())
			e.Logs.Close(j.ID)
			e.Kick()
			continue
		}
		e.Logs.Publish(logs.Event{Type: "job", RunID: j.RunID, JobID: j.ID})
		e.Kick()
		return a, nil
	}
	return nil, nil
}

// UnmatchedQueued counts queued jobs no online agent can run (for the UI).
func (e *Engine) UnmatchedQueued(ctx context.Context) map[int64]string {
	out := map[int64]string{}
	jobs, err := e.Store.QueuedJobs(ctx)
	if err != nil {
		return out
	}
	agents, _ := e.Store.ListAgents(ctx)
	for _, j := range jobs {
		ok := false
		for _, a := range agents {
			if a.Online && !a.Disabled && labelsMatch(j.Labels, a.Labels, a.Name) {
				ok = true
				break
			}
		}
		if !ok {
			out[j.ID] = "no online agent has labels " + strings.Join(j.Labels, ", ")
		}
	}
	return out
}

func (e *Engine) assignment(ctx context.Context, j *store.Job, agent *store.Agent) (*runner.Assignment, error) {
	run, err := e.Store.GetRun(ctx, j.RunID)
	if err != nil {
		return nil, err
	}
	p, err := e.Store.GetPipeline(ctx, run.PipelineID)
	if err != nil {
		return nil, err
	}
	spec, err := pipeline.Parse([]byte(run.Config))
	if err != nil {
		return nil, err
	}
	var job pipeline.Job
	if err := jsonUnmarshal(j.Spec, &job); err != nil {
		return nil, err
	}
	jobs, err := e.Store.RunJobs(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	sec, err := e.Secrets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	cred := ""
	if p.Credential != "" {
		v, ok := sec[p.Credential]
		if !ok {
			return nil, fmt.Errorf("repository credential secret %q not found", p.Credential)
		}
		cred = v
	}
	// Secret-type params are delivered as secrets so they get masked.
	params := map[string]string{}
	for k, v := range run.Params {
		params[k] = v
	}
	for _, prm := range spec.Params {
		if prm.Type == "secret" && params[prm.Name] != "" {
			sec["PARAM_"+strings.ToUpper(prm.Name)] = params[prm.Name]
		}
	}
	plugins := map[string]string{}
	if list, err := e.Store.ListPlugins(ctx); err == nil {
		for _, pl := range list {
			if pl.Enabled {
				plugins[pl.Name] = pl.Manifest
			}
		}
	}
	vars := Vars(p, run, jobs, j)
	vars["params"] = params
	cfgVars, err := e.Store.VariablesFor(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	vars["vars"] = cfgVars
	a := &runner.Assignment{
		JobID: j.ID, RunID: run.ID, RunNumber: run.Number, PipelineID: p.ID, Pipeline: p.Name, Key: j.Key, Attempt: j.Attempt,
		Repo: runner.Repo{URL: p.RepoURL, Branch: run.Branch, Tag: run.Tag, Commit: run.CommitSHA, Credential: cred},
		Job:  job, Defaults: spec.Defaults, Env: spec.Env, Vars: vars, Secrets: sec, Plugins: plugins,
		ServerURL: e.ServerURL(),
	}
	if a.Env == nil {
		a.Env = map[string]string{}
	}
	if qs, err := e.Store.QuarantinedTests(ctx, p.ID); err == nil {
		for _, q := range qs {
			a.Quarantined = append(a.Quarantined, store.TestKey(q.Suite, q.Name))
		}
	}
	if dir, ok := strings.CutPrefix(p.RepoURL, "local:"); ok { // `goose run`
		a.Repo = runner.Repo{LocalPath: dir, Branch: run.Branch, Commit: run.CommitSHA}
	}
	if cfg := e.JenkinsConfig(ctx); cfg != nil {
		a.Jenkins = cfg
	}
	return a, nil
}

// ---- agent reporting (shared by the built-in agent and the HTTP API) ----

func (e *Engine) ownedJob(ctx context.Context, agentID, jobID int64) (*store.Job, error) {
	j, err := e.Store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if !j.AgentID.Valid || j.AgentID.Int64 != agentID {
		return nil, ErrForbidden
	}
	return j, nil
}

// AgentLog appends log output.
func (e *Engine) AgentLog(ctx context.Context, agentID, jobID int64, data []byte) error {
	j, err := e.ownedJob(ctx, agentID, jobID)
	if err != nil {
		return err
	}
	if store.Terminal(j.Status) {
		return nil
	}
	_, err = e.Logs.Append(jobID, data)
	return err
}

// AgentSteps stores step progress.
func (e *Engine) AgentSteps(ctx context.Context, agentID, jobID int64, steps []store.StepState) error {
	j, err := e.ownedJob(ctx, agentID, jobID)
	if err != nil {
		return err
	}
	if err := e.Store.SetJobSteps(ctx, jobID, steps); err != nil {
		return err
	}
	e.Logs.Publish(logs.Event{Type: "job", RunID: j.RunID, JobID: jobID})
	return nil
}

// AgentArtifact stores an uploaded artifact file.
func (e *Engine) AgentArtifact(ctx context.Context, agentID, jobID int64, rel string, r io.Reader) error {
	j, err := e.ownedJob(ctx, agentID, jobID)
	if err != nil {
		return err
	}
	clean := filepath.ToSlash(filepath.Clean("/" + rel))[1:]
	if clean == "" || strings.HasPrefix(clean, "..") {
		return fmt.Errorf("invalid artifact path")
	}
	dest := filepath.Join(e.ArtifactDir(j.RunID), fmt.Sprint(jobID), filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, r)
	f.Close()
	if err != nil {
		return err
	}
	if err := e.Store.AddArtifact(ctx, &store.Artifact{RunID: j.RunID, JobID: jobID, Path: clean, Size: n}); err != nil {
		return err
	}
	e.Logs.Publish(logs.Event{Type: "artifact", RunID: j.RunID, JobID: jobID})
	return nil
}

// AgentTests stores parsed test cases.
func (e *Engine) AgentTests(ctx context.Context, agentID, jobID int64, cases []store.TestCase) error {
	j, err := e.ownedJob(ctx, agentID, jobID)
	if err != nil {
		return err
	}
	for i := range cases {
		cases[i].RunID, cases[i].JobID = j.RunID, jobID
	}
	return e.Store.AddTestCases(ctx, cases)
}

// AgentHeartbeat extends the lease and reports cancellation.
func (e *Engine) AgentHeartbeat(ctx context.Context, agentID, jobID int64) (bool, error) {
	j, err := e.ownedJob(ctx, agentID, jobID)
	if err != nil {
		return false, err
	}
	_ = e.Store.TouchAgent(ctx, agentID)
	if j.Status != store.StatusRunning {
		return true, nil
	}
	r, err := e.Store.GetRun(ctx, j.RunID)
	if err != nil {
		return false, err
	}
	if r.Status == store.StatusCancelled {
		return true, nil
	}
	return false, e.Store.ExtendLease(ctx, jobID, LeaseDuration)
}

// AgentComplete records a job result, retrying failed jobs when allowed.
func (e *Engine) AgentComplete(ctx context.Context, agentID, jobID int64, res runner.Result) error {
	j, err := e.ownedJob(ctx, agentID, jobID)
	if err != nil {
		return err
	}
	if store.Terminal(j.Status) {
		return nil
	}
	if len(res.Outputs) > 0 {
		_ = e.Store.SetJobOutputs(ctx, jobID, res.Outputs)
	}
	status := res.Status
	switch status {
	case store.StatusSuccess, store.StatusFailed, store.StatusCancelled:
	default:
		status = store.StatusFailed
	}
	if status == store.StatusFailed && j.Attempt < j.MaxAttempts {
		if r, err := e.Store.GetRun(ctx, j.RunID); err == nil && r.Status != store.StatusCancelled {
			e.Logs.Reset(jobID)
			e.Logs.Append(jobID, []byte(fmt.Sprintf("\x1b[33m↻ Attempt %d failed (%s); retrying (%d/%d)\x1b[0m\n", j.Attempt, res.Error, j.Attempt+1, j.MaxAttempts)))
			if err := e.Store.RequeueJob(ctx, jobID, j.Attempt+1); err != nil {
				return err
			}
			e.Logs.Publish(logs.Event{Type: "job", RunID: j.RunID, JobID: jobID})
			e.notifyWork()
			return nil
		}
	}
	if err := e.Store.SetJobStatus(ctx, jobID, status, res.Error); err != nil {
		return err
	}
	e.Logs.Close(jobID)
	e.Logs.Publish(logs.Event{Type: "job", RunID: j.RunID, JobID: jobID, Data: status})
	e.Kick()
	return nil
}

// ---- built-in agent ----

type localReporter struct {
	e       *Engine
	agentID int64
}

func (l localReporter) Log(ctx context.Context, jobID int64, data []byte) error {
	return l.e.AgentLog(ctx, l.agentID, jobID, data)
}
func (l localReporter) Steps(ctx context.Context, jobID int64, s []store.StepState) error {
	return l.e.AgentSteps(ctx, l.agentID, jobID, s)
}
func (l localReporter) Artifact(ctx context.Context, jobID int64, path string, r io.Reader, _ int64) error {
	return l.e.AgentArtifact(ctx, l.agentID, jobID, path, r)
}
func (l localReporter) Tests(ctx context.Context, jobID int64, c []store.TestCase) error {
	return l.e.AgentTests(ctx, l.agentID, jobID, c)
}
func (l localReporter) Heartbeat(ctx context.Context, jobID int64) (bool, error) {
	return l.e.AgentHeartbeat(ctx, l.agentID, jobID)
}
func (l localReporter) Complete(ctx context.Context, jobID int64, r runner.Result) error {
	return l.e.AgentComplete(ctx, l.agentID, jobID, r)
}

// StartBuiltinAgent runs jobs inside the server process.
func (e *Engine) StartBuiltinAgent(ctx context.Context, name string, capacity int, extraLabels []string, version string) error {
	labels := []string{"builtin", runtime.GOOS, runtime.GOARCH}
	executors := []string{"shell"}
	if runner.DockerAvailable() {
		labels = append(labels, "docker")
		executors = append(executors, "docker")
	}
	labels = append(labels, extraLabels...)
	ag := &store.Agent{Name: name, Labels: labels, Capacity: capacity, Builtin: true, Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Executors: executors}
	if err := e.Store.UpsertAgent(ctx, ag); err != nil {
		return err
	}
	r := &runner.Runner{WorkDir: e.WorkDir, Agent: name}
	e.setBuiltinRunner(ag.ID, r)
	rep := localReporter{e: e, agentID: ag.ID}
	slots := make(chan struct{}, 64)
	go func() {
		hb := time.NewTicker(15 * time.Second)
		defer hb.Stop()
		for {
			_ = e.Store.TouchAgent(ctx, ag.ID)
			cur, err := e.Store.GetAgent(ctx, ag.ID)
			if err == nil {
				ag = cur
			}
			for {
				a, err := e.Lease(ctx, ag)
				if err != nil {
					e.Log.Warn("lease", "err", err)
					break
				}
				if a == nil {
					break
				}
				slots <- struct{}{}
				go func(a *runner.Assignment) {
					defer func() { <-slots }()
					defer func() {
						if p := recover(); p != nil {
							e.Log.Error("job panic", "job", a.JobID, "panic", p)
							_ = rep.Complete(context.Background(), a.JobID, runner.Result{Status: store.StatusFailed, Error: fmt.Sprintf("internal error: %v", p)})
						}
						e.Kick()
					}()
					r.Execute(ctx, a, rep)
				}(a)
			}
			select {
			case <-ctx.Done():
				return
			case <-e.WaitForWork():
			case <-hb.C:
			case <-time.After(3 * time.Second):
			}
		}
	}()
	return nil
}

// ---- Jenkins bridge configuration ----

// JenkinsConfig returns the active bridge config, or nil when disabled.
func (e *Engine) JenkinsConfig(ctx context.Context) *jenkins.Config {
	s, _ := e.Store.Settings(ctx, "jenkins.")
	tok := s["jenkins.token"]
	if tok != "" {
		tok, _ = e.Box.Open(tok)
	}
	switch s["jenkins.mode"] {
	case "managed":
		port := 8099
		fmt.Sscanf(s["jenkins.port"], "%d", &port)
		return &jenkins.Config{URL: fmt.Sprintf("http://127.0.0.1:%d", port), User: "goose", Token: tok}
	case "external":
		if s["jenkins.url"] == "" {
			return nil
		}
		return &jenkins.Config{URL: s["jenkins.url"], User: s["jenkins.user"], Token: tok, PathMap: s["jenkins.path_map"], Node: s["jenkins.node"]}
	}
	return nil
}

// ManagedJenkins describes the managed controller from settings.
func (e *Engine) ManagedJenkins(ctx context.Context) *jenkins.Managed {
	s, _ := e.Store.Settings(ctx, "jenkins.")
	port := 8099
	fmt.Sscanf(s["jenkins.port"], "%d", &port)
	tok := s["jenkins.token"]
	if tok != "" {
		tok, _ = e.Box.Open(tok)
	}
	var extra []string
	if s["jenkins.plugins"] != "" {
		extra = strings.Split(s["jenkins.plugins"], ",")
	}
	return &jenkins.Managed{Container: "goose-jenkins", Image: s["jenkins.image"], Port: port, User: "goose", Password: tok,
		DataDir: e.DataDir, WorkDir: e.WorkDir, Plugins: extra}
}
