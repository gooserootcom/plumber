// Package engine plans runs, schedules jobs across agents and drives runs to completion.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"goosecicd/internal/jenkins"
	"goosecicd/internal/logs"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/scm"
	"goosecicd/internal/secrets"
	"goosecicd/internal/store"
)

// LeaseDuration is how long a job lease lasts without a heartbeat.
const LeaseDuration = 90 * time.Second

// Engine coordinates everything that happens after a trigger.
type Engine struct {
	Store   *store.Store
	Logs    *logs.Store
	Box     *secrets.Box
	DataDir string
	WorkDir string
	Catalog *jenkins.Catalog
	Log     *slog.Logger

	kick chan struct{}

	wakeMu sync.Mutex
	wake   chan struct{} // closed when new jobs are queued

	specMu sync.RWMutex
	specs  map[int64]*pipeline.Spec

	cron    *cron.Cron
	cronMu  sync.Mutex
	cronIDs map[int64][]cron.EntryID

	evalMu sync.Mutex
}

// New creates an engine.
func New(st *store.Store, lg *logs.Store, box *secrets.Box, dataDir, workDir string, log *slog.Logger) *Engine {
	return &Engine{
		Store: st, Logs: lg, Box: box, DataDir: dataDir, WorkDir: workDir, Log: log,
		Catalog: &jenkins.Catalog{},
		kick:    make(chan struct{}, 1),
		wake:    make(chan struct{}),
		specs:   map[int64]*pipeline.Spec{},
		cron:    cron.New(cron.WithParser(cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor))),
		cronIDs: map[int64][]cron.EntryID{},
	}
}

// ArtifactDir is where a run's artifacts live.
func (e *Engine) ArtifactDir(runID int64) string {
	return filepath.Join(e.DataDir, "artifacts", fmt.Sprint(runID))
}

// ServerURL returns the configured external URL.
func (e *Engine) ServerURL() string {
	if u := e.Store.Setting(context.Background(), "server.url"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "http://localhost:8080"
}

// Start launches the scheduler, cron and janitor loops.
func (e *Engine) Start(ctx context.Context) {
	e.recover(ctx)
	go e.loop(ctx)
	go e.janitor(ctx)
	e.cron.Start()
	go func() {
		pls, err := e.Store.ListPipelines(ctx)
		if err != nil {
			return
		}
		for _, p := range pls {
			e.RefreshSpec(ctx, p)
		}
	}()
	go func() { <-ctx.Done(); e.cron.Stop() }()
}

// Kick asks the scheduler to re-evaluate soon.
func (e *Engine) Kick() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// WaitForWork returns a channel closed when new jobs get queued.
func (e *Engine) WaitForWork() <-chan struct{} {
	e.wakeMu.Lock()
	defer e.wakeMu.Unlock()
	return e.wake
}

func (e *Engine) notifyWork() {
	e.wakeMu.Lock()
	close(e.wake)
	e.wake = make(chan struct{})
	e.wakeMu.Unlock()
}

// recover handles jobs left running by a previous server process.
func (e *Engine) recover(ctx context.Context) {
	jobs, err := e.Store.JobsByStatus(ctx, store.StatusRunning)
	if err != nil {
		return
	}
	for _, j := range jobs {
		a, err := e.Store.GetAgent(ctx, j.AgentID.Int64)
		if err == nil && !a.Builtin {
			continue // remote agents keep running; the lease decides
		}
		e.requeueOrFail(ctx, j, "server restarted while the job was running")
	}
	e.Kick()
}

func (e *Engine) loop(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	leases := time.NewTicker(15 * time.Second)
	defer leases.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-e.kick:
		case <-leases.C:
			e.expireLeases(ctx)
		}
		e.Evaluate(ctx)
	}
}

func (e *Engine) expireLeases(ctx context.Context) {
	jobs, err := e.Store.ExpiredLeases(ctx)
	if err != nil {
		return
	}
	for _, j := range jobs {
		e.Logs.Append(j.ID, []byte("\n\x1b[31m✖ Lost contact with agent "+j.AgentName+"\x1b[0m\n"))
		e.requeueOrFail(ctx, j, "lost contact with agent "+j.AgentName)
	}
	if len(jobs) > 0 {
		e.Kick()
	}
}

func (e *Engine) requeueOrFail(ctx context.Context, j *store.Job, reason string) {
	if j.Attempt < j.MaxAttempts {
		e.Logs.Reset(j.ID)
		_ = e.Store.RequeueJob(ctx, j.ID, j.Attempt+1)
		e.notifyWork()
	} else {
		_ = e.Store.SetJobStatus(ctx, j.ID, store.StatusFailed, reason)
		e.Logs.Close(j.ID)
	}
	e.Logs.Publish(logs.Event{Type: "job", RunID: j.RunID, JobID: j.ID})
}

// janitor prunes old runs and their files.
func (e *Engine) janitor(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		e.Store.PurgeSessions(ctx)
		keep := 200
		fmt.Sscanf(e.Store.Setting(ctx, "retention.runs"), "%d", &keep)
		if keep < 1 {
			continue
		}
		// Collect job ids first so their logs can be deleted with the run.
		ids, err := e.Store.PruneRuns(ctx, keep)
		if err != nil {
			e.Log.Warn("prune runs", "err", err)
			continue
		}
		for _, id := range ids {
			_ = os.RemoveAll(e.ArtifactDir(id))
		}
		e.cleanOrphanLogs(ctx)
	}
}

func (e *Engine) cleanOrphanLogs(ctx context.Context) {
	dir := filepath.Join(e.DataDir, "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, en := range entries {
		var id int64
		if _, err := fmt.Sscanf(en.Name(), "job-%d.log", &id); err != nil {
			continue
		}
		if _, err := e.Store.GetJob(ctx, id); errors.Is(err, store.ErrNotFound) {
			_ = os.Remove(filepath.Join(dir, en.Name()))
		}
	}
}

// ---- spec cache, cron and polling ----

// Spec returns the cached spec of a pipeline (may be nil).
func (e *Engine) Spec(id int64) *pipeline.Spec {
	e.specMu.RLock()
	defer e.specMu.RUnlock()
	return e.specs[id]
}

// RefreshSpec reloads a pipeline's spec and (re)schedules its cron/poll triggers.
func (e *Engine) RefreshSpec(ctx context.Context, p *store.Pipeline) error {
	spec, _, err := e.LoadSpec(ctx, p, "", "")
	e.specMu.Lock()
	if err == nil {
		e.specs[p.ID] = spec
	} else if _, ok := e.specs[p.ID]; !ok {
		e.specs[p.ID] = nil
	}
	e.specMu.Unlock()
	e.scheduleCron(p, spec)
	return err
}

// ForgetPipeline drops caches for a deleted pipeline.
func (e *Engine) ForgetPipeline(id int64) {
	e.specMu.Lock()
	delete(e.specs, id)
	e.specMu.Unlock()
	e.scheduleCron(&store.Pipeline{ID: id}, nil)
}

func (e *Engine) scheduleCron(p *store.Pipeline, spec *pipeline.Spec) {
	e.cronMu.Lock()
	defer e.cronMu.Unlock()
	for _, id := range e.cronIDs[p.ID] {
		e.cron.Remove(id)
	}
	delete(e.cronIDs, p.ID)
	if spec == nil {
		return
	}
	pid := p.ID
	for _, expr := range spec.On.Cron {
		id, err := e.cron.AddFunc(expr, func() {
			ctx := context.Background()
			pl, err := e.Store.GetPipeline(ctx, pid)
			if err != nil || pl.Paused {
				return
			}
			if _, err := e.Trigger(ctx, TriggerRequest{PipelineID: pid, Trigger: "cron", Actor: "cron", Event: "cron", Branch: pl.Branch}); err != nil {
				e.Log.Warn("cron trigger", "pipeline", pl.Name, "err", err)
			}
		})
		if err != nil {
			e.Log.Warn("invalid cron", "pipeline", p.Name, "expr", expr, "err", err)
			continue
		}
		e.cronIDs[p.ID] = append(e.cronIDs[p.ID], id)
	}
	if spec.On.Poll != "" {
		id, err := e.cron.AddFunc(spec.On.Poll, func() { e.poll(pid) })
		if err == nil {
			e.cronIDs[p.ID] = append(e.cronIDs[p.ID], id)
		}
	}
}

func (e *Engine) poll(pid int64) {
	ctx := context.Background()
	p, err := e.Store.GetPipeline(ctx, pid)
	if err != nil || p.Paused || p.RepoURL == "" {
		return
	}
	cred, _ := e.secretValue(ctx, p.ID, p.Credential)
	sha, err := scm.LsRemote(ctx, p.RepoURL, p.Branch, cred)
	if err != nil {
		e.Log.Warn("scm poll", "pipeline", p.Name, "err", err)
		return
	}
	if sha == p.LastPollSHA {
		return
	}
	first := p.LastPollSHA == ""
	_ = e.Store.SetPollSHA(ctx, p.ID, sha)
	if first {
		return // establish a baseline without triggering
	}
	_, _ = e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "poll", Actor: "scm-poll", Event: "push", Branch: p.Branch, Commit: sha})
}

// LoadSpec returns the spec for a pipeline: inline config or fetched from the repo.
func (e *Engine) LoadSpec(ctx context.Context, p *store.Pipeline, ref, sha string) (*pipeline.Spec, string, error) {
	src := p.Config
	if p.ConfigSource == "repo" {
		if p.RepoURL == "" {
			return nil, "", fmt.Errorf("config source is 'repo' but no repository URL is set")
		}
		cred, err := e.secretValue(ctx, p.ID, p.Credential)
		if err != nil {
			return nil, "", err
		}
		if ref == "" {
			ref = p.Branch
		}
		b, _, err := scm.FetchFile(ctx, p.RepoURL, ref, sha, p.ConfigPath, cred)
		if err != nil {
			return nil, "", err
		}
		src = string(b)
	}
	spec, err := pipeline.Parse([]byte(src))
	return spec, src, err
}

func (e *Engine) secretValue(ctx context.Context, pipelineID int64, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	all, err := e.Store.SecretsFor(ctx, pipelineID)
	if err != nil {
		return "", err
	}
	enc, ok := all[name]
	if !ok {
		return "", fmt.Errorf("secret %q not found", name)
	}
	return e.Box.Open(enc)
}

// Secrets decrypts every secret visible to a pipeline.
func (e *Engine) Secrets(ctx context.Context, pipelineID int64) (map[string]string, error) {
	all, err := e.Store.SecretsFor(ctx, pipelineID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for k, enc := range all {
		v, err := e.Box.Open(enc)
		if err != nil {
			return nil, fmt.Errorf("secret %s: cannot decrypt (master key changed?)", k)
		}
		out[k] = v
	}
	return out, nil
}

// UpstreamFinished triggers pipelines that listen for another pipeline's completion.
func (e *Engine) upstreamFinished(ctx context.Context, run *store.Run) {
	e.specMu.RLock()
	var hits []int64
	for id, spec := range e.specs {
		if spec == nil || id == run.PipelineID {
			continue
		}
		for _, u := range spec.On.Pipeline {
			if u.Name != run.PipelineName {
				continue
			}
			want := u.Status
			if len(want) == 0 {
				want = []string{"success"}
			}
			for _, w := range want {
				if w == "any" || w == run.Status || (w == "failure" && run.Status == store.StatusFailed) {
					hits = append(hits, id)
					break
				}
			}
		}
	}
	e.specMu.RUnlock()
	sort.Slice(hits, func(i, j int) bool { return hits[i] < hits[j] })
	for _, id := range hits {
		p, err := e.Store.GetPipeline(ctx, id)
		if err != nil || p.Paused {
			continue
		}
		_, err = e.Trigger(ctx, TriggerRequest{PipelineID: id, Trigger: "upstream", Actor: fmt.Sprintf("%s #%d", run.PipelineName, run.Number),
			Event: "upstream", Branch: p.Branch, Params: map[string]string{}})
		if err != nil {
			e.Log.Warn("upstream trigger", "pipeline", p.Name, "err", err)
		}
	}
}
