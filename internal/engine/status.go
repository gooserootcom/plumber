package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"goosecicd/internal/pipeline"
	"goosecicd/internal/scm"
	"goosecicd/internal/store"
)

// statusReporter serialises commit-status posts per run and skips repeats.
type statusReporter struct {
	mu   sync.Mutex
	runs map[int64]*runReport
}

type runReport struct {
	mu     sync.Mutex
	posted string // last state+description posted
	warned bool   // a failure was already written to the audit log
}

func (s *statusReporter) get(id int64) *runReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs == nil {
		s.runs = map[int64]*runReport{}
	}
	r := s.runs[id]
	if r == nil {
		r = &runReport{}
		s.runs[id] = r
	}
	return r
}

func (s *statusReporter) done(id int64) {
	s.mu.Lock()
	delete(s.runs, id)
	s.mu.Unlock()
}

// reportStatus posts the run's current status to its Git host in the background.
// It always reads the latest state, so out-of-order calls converge on the right result.
func (e *Engine) reportStatus(runID int64) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		e.postStatus(ctx, runID)
	}()
}

func (e *Engine) postStatus(ctx context.Context, runID int64) {
	rep := e.status.get(runID)
	rep.mu.Lock()
	defer rep.mu.Unlock()

	r, err := e.Store.GetRun(ctx, runID)
	if err != nil {
		return
	}
	target, cs, ok := e.statusTarget(ctx, r)
	if !ok {
		e.status.done(runID)
		return
	}
	if cs.State+"\x00"+cs.Description == rep.posted {
		return
	}
	if err := scm.PostStatus(ctx, target, cs); err != nil {
		e.Log.Warn("commit status", "run", r.ID, "pipeline", r.PipelineName, "err", err)
		if !rep.warned {
			rep.warned = true
			e.Store.Audit(ctx, "system", "commit_status.failed", fmt.Sprintf("%s #%d", r.PipelineName, r.Number), err.Error())
		}
		if store.Terminal(r.Status) {
			e.status.done(runID)
		}
		return
	}
	rep.posted = cs.State + "\x00" + cs.Description
	if store.Terminal(r.Status) {
		e.status.done(runID)
	}
}

// statusTarget decides whether and what to report for a run.
func (e *Engine) statusTarget(ctx context.Context, r *store.Run) (scm.StatusTarget, scm.CommitStatus, bool) {
	if r.CommitSHA == "" {
		return scm.StatusTarget{}, scm.CommitStatus{}, false
	}
	p, err := e.Store.GetPipeline(ctx, r.PipelineID)
	if err != nil || p.RepoURL == "" {
		return scm.StatusTarget{}, scm.CommitStatus{}, false
	}
	var conf pipeline.CommitStatus
	if spec, err := pipeline.Parse([]byte(r.Config)); err == nil && spec.CommitStatus != nil {
		conf = *spec.CommitStatus
	} else if err != nil {
		// Configuration errors are still worth reporting, using the defaults.
		if c := e.Spec(p.ID); c != nil && c.CommitStatus != nil {
			conf = *c.CommitStatus
		}
	}
	if conf.Disabled {
		return scm.StatusTarget{}, scm.CommitStatus{}, false
	}

	token := ""
	if conf.Token != "" {
		sec, _ := e.Secrets(ctx, p.ID)
		vars, _ := e.Store.VariablesFor(ctx, p.ID)
		token, _ = pipeline.Interpolate(conf.Token, &pipeline.Context{Vars: map[string]any{"secrets": sec, "vars": vars, "params": r.Params, "branch": r.Branch}})
	} else {
		token, _ = e.secretValue(ctx, p.ID, p.Credential)
		if strings.Contains(token, "PRIVATE KEY") {
			token = "" // SSH keys cannot call the API; set commit_status.token
		}
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return scm.StatusTarget{}, scm.CommitStatus{}, false
	}
	// Unknown (self-hosted) host and nothing configured: stay quiet rather than guess.
	if conf == (pipeline.CommitStatus{}) && scm.ProviderForRepo(p.RepoURL) == "" {
		return scm.StatusTarget{}, scm.CommitStatus{}, false
	}

	name := conf.Context
	if name == "" {
		name = "plumber/" + r.PipelineName
	}
	state, desc := statusOf(r)
	return scm.StatusTarget{Provider: conf.Provider, APIURL: conf.APIURL, RepoURL: p.RepoURL, SHA: r.CommitSHA, Token: token},
		scm.CommitStatus{State: state, Context: name, Description: desc, TargetURL: fmt.Sprintf("%s/runs/%d", e.ServerURL(), r.ID)}, true
}

// statusOf maps a run to a provider-neutral state and a short description.
func statusOf(r *store.Run) (string, string) {
	num := fmt.Sprintf("#%d", r.Number)
	switch r.Status {
	case store.StatusQueued, store.StatusPending:
		return scm.StatePending, num + " queued"
	case store.StatusWaiting:
		return scm.StatePending, num + " waiting for approval"
	case store.StatusRunning:
		return scm.StateRunning, num + " running"
	case store.StatusSuccess:
		d := ""
		if r.StartedAt.Valid && r.FinishedAt.Valid {
			d = " in " + r.FinishedAt.Time.Sub(r.StartedAt.Time).Round(time.Second).String()
		}
		return scm.StateSuccess, num + " passed" + d
	case store.StatusCancelled:
		return scm.StateCancelled, num + " cancelled"
	default:
		desc := num + " failed"
		if r.Error != "" {
			desc += ": " + r.Error
		}
		return scm.StateFailure, desc
	}
}
