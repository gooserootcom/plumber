package engine

import (
	"context"
	"testing"
	"time"

	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

func waitRuns(t *testing.T, e *Engine, pid int64, n int) []*store.Run {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, _ := e.Store.ListRuns(context.Background(), store.RunFilter{PipelineID: pid})
		if len(runs) >= n || time.Now().After(deadline) {
			return runs
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestScheduleCatchUp(t *testing.T) {
	e, ctx := newTestEngine(t)
	cfg := `
params: [{ name: suite, default: quick }]
on:
  cron:
    - { schedule: "0 3 * * *", timezone: UTC, branch: nightly, params: { suite: full }, catch_up: true }
jobs: { a: { steps: [echo $PARAM_SUITE] } }
`
	p := &store.Pipeline{Name: "nightly", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	spec, _ := pipeline.Parse([]byte(cfg))
	key := scheduleKey(0, spec.On.Cron[0].Expr(""))

	// First sight: only a baseline is recorded.
	if err := e.RefreshSpec(ctx, p); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if runs := waitRuns(t, e, p.ID, 0); len(runs) != 0 {
		t.Fatalf("baseline must not start a run, got %d", len(runs))
	}
	if _, fired, ok, _ := e.Store.ScheduleRun(ctx, p.ID, key); !ok || fired {
		t.Fatal("baseline not recorded")
	}

	// Pretend the server was down across a 03:00 slot.
	_ = e.Store.SetScheduleRun(ctx, p.ID, key, time.Now().Add(-48*time.Hour), false)
	_ = e.RefreshSpec(ctx, p)
	runs := waitRuns(t, e, p.ID, 1)
	if len(runs) != 1 {
		t.Fatalf("want 1 catch-up run, got %d", len(runs))
	}
	r := runs[0]
	if r.Trigger != "cron" || r.Actor != "cron (missed run)" || r.Branch != "nightly" || r.Params["suite"] != "full" {
		t.Errorf("run = trigger %s actor %q branch %s params %v", r.Trigger, r.Actor, r.Branch, r.Params)
	}

	// Refreshing again does not repeat it.
	_ = e.RefreshSpec(ctx, p)
	time.Sleep(500 * time.Millisecond)
	if runs := waitRuns(t, e, p.ID, 2); len(runs) != 1 {
		t.Fatalf("catch-up repeated: %d runs", len(runs))
	}
	info := e.Schedules(ctx, p.ID)
	if len(info) != 1 || len(info[0].Next) != 3 || info[0].LastRun == nil || info[0].Since != nil || info[0].Timezone != "UTC" || info[0].Next[0].UTC().Hour() != 3 {
		t.Errorf("schedules = %+v", info)
	}
}
