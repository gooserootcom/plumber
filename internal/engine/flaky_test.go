package engine

import (
	"strings"
	"testing"
	"time"

	"goosecicd/internal/store"
)

func outcome(run int64, commit, job, name, status string) store.TestOutcome {
	return store.TestOutcome{Suite: "unit", Name: name, Status: status, JobKey: job, RunID: run, RunNumber: run, Commit: commit, At: time.Unix(run, 0)}
}

func TestAnalyseFlaky(t *testing.T) {
	hist := []store.TestOutcome{
		// same commit, same job: failed then passed on re-run → flaky
		outcome(1, "c1", "test", "login", "failed"),
		outcome(2, "c1", "test", "login", "passed"),
		// fails only on one matrix variant, every time → NOT flaky
		outcome(1, "c1", "test (os=win)", "paths", "failed"),
		outcome(1, "c1", "test (os=linux)", "paths", "passed"),
		outcome(2, "c1", "test (os=win)", "paths", "failed"),
		outcome(2, "c1", "test (os=linux)", "paths", "passed"),
		// flips across commits: pass, fail, pass → flaky
		outcome(3, "c2", "test", "upload", "passed"),
		outcome(4, "c3", "test", "upload", "failed"),
		outcome(5, "c4", "test", "upload", "passed"),
		// broke once and was fixed: pass, fail → one flip, not flaky
		outcome(3, "c2", "test", "parser", "passed"),
		outcome(4, "c3", "test", "parser", "failed"),
		// always passes
		outcome(5, "c4", "test", "stable", "passed"),
	}
	h := analyseFlaky(hist, map[string]bool{"unit::upload": true}, nil)
	got := map[string]FlakyTest{}
	for _, f := range h.Flaky {
		got[f.Name] = f
	}
	if len(got) != 2 {
		t.Fatalf("flaky = %+v, want login and upload", h.Flaky)
	}
	if l := got["login"]; l.SameCommit != 1 || l.LastRun != 1 || l.Quarantined {
		t.Errorf("login = %+v", l)
	}
	if u := got["upload"]; u.Flips != 2 || !u.Quarantined || u.SameCommit != 0 {
		t.Errorf("upload = %+v", u)
	}
	if h.Flaky[0].Name != "login" {
		t.Errorf("same-commit flakiness should rank first: %+v", h.Flaky)
	}
	if h.Analysed != 5 {
		t.Errorf("analysed = %d runs, want 5", h.Analysed)
	}
}

func TestQuarantinedFailureDoesNotFailJob(t *testing.T) {
	e, ctx := newTestEngine(t)
	cfg := `
jobs:
  test:
    steps:
      - run: |
          mkdir -p reports
          cat > reports/junit.xml <<'XML'
          <testsuite name="unit">
            <testcase name="stable"/>
            <testcase name="sometimes"><failure message="timeout">boom</failure></testcase>
          </testsuite>
          XML
    tests: [reports/*.xml]
`
	p := &store.Pipeline{Name: "q", Branch: "main", ConfigSource: "inline", Config: cfg}
	_ = e.Store.CreatePipeline(ctx, p)

	run1, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t", Commit: "abc"})
	if r := waitRun(t, e, run1.ID, store.StatusSuccess, store.StatusFailed); r.Status != store.StatusFailed {
		t.Fatalf("without quarantine the run must fail, got %s", r.Status)
	}

	if err := e.Store.Quarantine(ctx, p.ID, store.QuarantinedTest{Suite: "unit", Name: "sometimes", Reason: "flaky timeout", CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	run2, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t", Commit: "abc"})
	if r := waitRun(t, e, run2.ID, store.StatusSuccess, store.StatusFailed); r.Status != store.StatusSuccess {
		t.Fatalf("quarantined failure must not fail the run, got %s %s", r.Status, r.Error)
	}
	cases, _ := e.Store.RunTests(ctx, run2.ID)
	var q *store.TestCase
	for i := range cases {
		if cases[i].Name == "sometimes" {
			q = &cases[i]
		}
	}
	if q == nil || q.Status != "failed" || !q.Quarantined {
		t.Fatalf("quarantined case = %+v", q)
	}
	jobs, _ := e.Store.RunJobs(ctx, run2.ID)
	b, _ := e.Logs.Read(jobs[0].ID, 0)
	if !strings.Contains(string(b), "ignored because the test is quarantined: sometimes") {
		t.Errorf("log should explain the ignored failure:\n%s", b)
	}
	// Both runs built the same commit; the analysis now sees a fail on that commit, and
	// the quarantine list comes back with the report.
	h, err := e.TestHealth(ctx, p.ID)
	if err != nil || len(h.Quarantined) != 1 || h.Quarantined[0].CreatedBy != "alice" {
		t.Fatalf("health = %+v %v", h, err)
	}
	if ok, _ := e.Store.Unquarantine(ctx, p.ID, "unit", "sometimes"); !ok {
		t.Error("unquarantine reported nothing removed")
	}
}
