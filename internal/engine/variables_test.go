package engine

import (
	"strings"
	"testing"

	"goosecicd/internal/store"
)

// Global and pipeline-scoped variables reach steps and job conditions as
// ${{ vars.NAME }}; the pipeline scope wins, and values are not masked.
func TestVariablesScopes(t *testing.T) {
	e, ctx := newTestEngine(t)
	cfg := `
name: vars
env:
  REGION: ${{ vars.REGION }}
jobs:
  use:
    steps:
      - test "$REGION" = eu-west-1
      - test "${{ vars.TIER }}" = pipeline-tier
      - echo "tier=${{ vars.TIER }} only=${{ vars.GLOBAL_ONLY }} missing=[${{ vars.NOPE }}]"
  gated:
    if: vars.DEPLOY == 'yes'
    steps:
      - echo should not run
`
	p := &store.Pipeline{Name: "vars", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	other := &store.Pipeline{Name: "other", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, other); err != nil {
		t.Fatal(err)
	}
	for _, v := range []*store.Variable{
		{Name: "REGION", Value: "eu-west-1"},
		{Name: "TIER", Value: "global-tier"},
		{Name: "GLOBAL_ONLY", Value: "g1"},
		{Name: "DEPLOY", Value: "no"},
		{Name: "TIER", PipelineID: p.ID, Value: "pipeline-tier"},
		{Name: "TIER", PipelineID: other.ID, Value: "other-tier"},
	} {
		if err := e.Store.PutVariable(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	// Upsert replaces the value in place.
	if err := e.Store.PutVariable(ctx, &store.Variable{Name: "GLOBAL_ONLY", Value: "g2"}); err != nil {
		t.Fatal(err)
	}

	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed)
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	var log string
	for _, j := range jobs {
		switch j.JobID {
		case "use":
			b, _ := e.Logs.Read(j.ID, 0)
			log = string(b)
		case "gated":
			if j.Status != store.StatusSkipped {
				t.Fatalf("gated job should be skipped by vars.DEPLOY, got %s", j.Status)
			}
		}
	}
	if r.Status != store.StatusSuccess {
		t.Fatalf("run failed: %s\n%s", r.Error, log)
	}
	if !strings.Contains(log, "tier=pipeline-tier only=g2 missing=[]") {
		t.Fatalf("unexpected variable values:\n%s", log)
	}

	// Deleting a pipeline removes its scoped variables, not the globals.
	if err := e.Store.DeletePipeline(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := e.Store.ListVariables(ctx, other.ID); len(left) != 0 {
		t.Fatalf("pipeline variables left behind: %v", left)
	}
	if all, _ := e.Store.VariablesFor(ctx, 0); all["TIER"] != "global-tier" || len(all) != 4 {
		t.Fatalf("globals changed: %v", all)
	}
}
