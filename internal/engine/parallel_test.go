package engine

import (
	"strings"
	"testing"
	"time"

	"goosecicd/internal/store"
)

func runConfig(t *testing.T, cfg string) (*Engine, *store.Run, []*store.Job) {
	t.Helper()
	e, ctx := newTestEngine(t)
	p := &store.Pipeline{Name: "par", Branch: "main", ConfigSource: "inline", ConfigPath: "goose.yml", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Error != "" {
		t.Fatal(run.Error)
	}
	r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed, store.StatusCancelled)
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	return e, r, jobs
}

func TestParallelSteps(t *testing.T) {
	e, r, jobs := runConfig(t, `
jobs:
  checks:
    steps:
      - echo setup > setup.txt
      - name: Checks
        env: { GROUP_VAR: shared }
        parallel:
          - run: sleep 1; echo "lint-out $GROUP_VAR"; echo LINT=done >> $GOOSE_ENV
            name: lint
          - run: sleep 1; test -f setup.txt; echo "unit-out $GROUP_VAR"
            name: unit
          - run: sleep 1; echo "types-out"
            name: types
          - name: never
            if: branch == 'nope'
            run: echo should-not-run
      - test "$LINT" = done
`)
	if r.Status != store.StatusSuccess {
		b, _ := e.Logs.Read(jobs[0].ID, 0)
		t.Fatalf("run %s: %s\n%s", r.Status, r.Error, b)
	}
	j := jobs[0]
	if len(j.Steps) != 6 {
		t.Fatalf("steps = %d, want 6 (1 + 4 children + 1)", len(j.Steps))
	}
	// The three 1s steps ran concurrently.
	lint, types := j.Steps[1], j.Steps[3]
	if lint.StartedAt == nil || types.FinishedAt == nil {
		t.Fatal("missing step timestamps")
	}
	if d := types.FinishedAt.Sub(*lint.StartedAt); d > 2500*time.Millisecond {
		t.Errorf("parallel steps took %s; they did not run concurrently", d)
	}
	wantStatus := []string{"success", "success", "success", "success", "skipped", "success"}
	for i, s := range j.Steps {
		if s.Status != wantStatus[i] {
			t.Errorf("step %d (%s) = %s, want %s", i, s.Name, s.Status, wantStatus[i])
		}
		if i >= 1 && i <= 4 && s.Group != "Checks" {
			t.Errorf("step %d group = %q, want Checks", i, s.Group)
		}
	}
	// Each child's output sits in its own section, in declaration order.
	b, _ := e.Logs.Read(j.ID, 0)
	for i, marker := range []string{"lint-out shared", "unit-out shared", "types-out"} {
		s := j.Steps[1+i]
		end := int64(len(b))
		if i < 2 {
			end = j.Steps[2+i].LogOffset
		}
		if s.LogOffset > end || !strings.Contains(string(b[s.LogOffset:end]), marker) {
			t.Errorf("%s: section [%d,%d) does not contain %q\n%s", s.Name, s.LogOffset, end, marker, b)
		}
	}
	if strings.Contains(string(b), "\nshould-not-run") {
		t.Error("skipped parallel step ran")
	}
}

func TestParallelFailFast(t *testing.T) {
	e, r, jobs := runConfig(t, `
jobs:
  checks:
    steps:
      - parallel:
          - { name: boom, run: "sleep 0.3; exit 3" }
          - { name: slow, run: "sleep 30; echo finished-slow" }
        fail_fast: true
      - echo after
`)
	if r.Status != store.StatusFailed {
		t.Fatalf("run %s, want failed", r.Status)
	}
	j := jobs[0]
	if !strings.Contains(j.Error, "boom") {
		t.Errorf("error %q should name the failing step", j.Error)
	}
	got := []string{j.Steps[0].Status, j.Steps[1].Status, j.Steps[2].Status}
	want := []string{"failed", "cancelled", "skipped"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("step %d = %s, want %s", i, got[i], want[i])
		}
	}
	if j.Steps[1].FinishedAt.Sub(*j.Steps[1].StartedAt) > 10*time.Second {
		t.Error("slow step was not cancelled")
	}
	b, _ := e.Logs.Read(j.ID, 0)
	if strings.Contains(string(b), "\nfinished-slow") {
		t.Error("slow step finished despite fail_fast")
	}
}

func TestParallelWithoutFailFastLetsSiblingsFinish(t *testing.T) {
	_, r, jobs := runConfig(t, `
jobs:
  checks:
    steps:
      - parallel:
          - { name: boom, run: "exit 1" }
          - { name: ok, run: "sleep 0.5; echo fine" }
          - { name: soft, run: "exit 2", continue_on_error: true }
`)
	if r.Status != store.StatusFailed {
		t.Fatalf("run %s, want failed", r.Status)
	}
	s := jobs[0].Steps
	if s[0].Status != "failed" || s[1].Status != "success" || s[2].Status != "failed" {
		t.Errorf("statuses = %s %s %s, want failed success failed", s[0].Status, s[1].Status, s[2].Status)
	}
	if !strings.Contains(jobs[0].Error, "boom") {
		t.Errorf("error %q should name boom", jobs[0].Error)
	}
}
