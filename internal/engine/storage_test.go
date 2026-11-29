package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"goosecicd/internal/runner"
	"goosecicd/internal/store"
)

const storageConfig = `
name: storage
jobs:
  build:
    cache: { key: deps-v1, paths: [deps] }
    steps:
      - mkdir -p deps dist && echo dep > deps/a && head -c 2048 /dev/zero > dist/a.bin && head -c 1024 /dev/zero > dist/b.bin
    artifacts: [dist/*.bin]
`

func TestStorageCleanAndRetention(t *testing.T) {
	e, ctx := newTestEngine(t)
	p := &store.Pipeline{Name: "storage", Branch: "main", ConfigSource: "inline", ConfigPath: "goose.yml", Config: storageConfig}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	var runs []int64
	for i := 0; i < 2; i++ {
		run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "tester"})
		if err != nil {
			t.Fatal(err)
		}
		if r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed); r.Status != store.StatusSuccess {
			t.Fatalf("run failed: %s", r.Error)
		}
		runs = append(runs, run.ID)
	}
	if n, b, _ := e.Store.ArtifactUsage(ctx); n != 4 || b != 6144 {
		t.Fatalf("usage = %d files %d bytes, want 4 / 6144", n, b)
	}

	// Size cap: keep at most 3 KiB -> the oldest run loses both of its artifacts.
	n, freed, err := e.pruneArtifacts(ctx, time.Time{}, 3072)
	if err != nil || n != 2 || freed != 3072 {
		t.Fatalf("cap prune = %d, %d, %v; want 2, 3072", n, freed, err)
	}
	if _, err := os.Stat(e.ArtifactDir(runs[0])); !os.IsNotExist(err) {
		t.Errorf("artifact dir of the oldest run should be removed, stat err = %v", err)
	}
	if a, _ := e.Store.RunArtifacts(ctx, runs[1]); len(a) != 2 {
		t.Errorf("newest run artifacts = %d, want 2", len(a))
	}

	// The overview sees the built-in agent's job cache.
	o, err := e.Storage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Agents) != 1 || o.Agents[0].Report == nil || o.Agents[0].Report.CacheFiles != 1 {
		t.Fatalf("agent overview = %+v", o.Agents)
	}

	// Manual clean: all artifacts and job caches.
	res, err := e.CleanStorage(ctx, CleanRequest{Artifacts: true, Agent: runner.CleanOptions{Caches: true, Workspaces: true}})
	if err != nil || res.ArtifactsRemoved != 2 || len(res.Agents) != 1 {
		t.Fatalf("clean = %+v, %v", res, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		o, _ = e.Storage(ctx)
		if a := o.Agents[0]; !a.Running && a.LastClean != nil {
			if a.Report.CacheFiles != 0 {
				t.Fatalf("caches left after clean: %+v", a.Report)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("built-in clean did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n, _, _ := e.Store.ArtifactUsage(ctx); n != 0 {
		t.Errorf("artifacts left = %d", n)
	}
	if _, err := os.Stat(filepath.Join(e.WorkDir, "cache", "1")); !os.IsNotExist(err) {
		t.Errorf("empty pipeline cache dir should be removed, err = %v", err)
	}
}

func TestAgentHeartbeatClean(t *testing.T) {
	e, ctx := newTestEngine(t)
	ag := &store.Agent{Name: "remote", Capacity: 1}
	if err := e.Store.UpsertAgent(ctx, ag); err != nil {
		t.Fatal(err)
	}
	out := e.AgentStorageHeartbeat(ctx, ag.ID, AgentHeartbeatIn{})
	if out.Clean != nil || out.Housekeeping.CacheMaxAgeDays != defaultCacheDays || out.Housekeeping.DockerImageDays != defaultDockerDays {
		t.Fatalf("idle heartbeat = %+v", out)
	}
	if _, err := e.CleanStorage(ctx, CleanRequest{Agent: runner.CleanOptions{Docker: true}, AgentIDs: []int64{ag.ID}}); err != nil {
		t.Fatal(err)
	}
	out = e.AgentStorageHeartbeat(ctx, ag.ID, AgentHeartbeatIn{})
	if out.Clean == nil || !out.Clean.Docker || out.Clean.ID == "" {
		t.Fatalf("pending clean not delivered: %+v", out)
	}
	id := out.Clean.ID
	// Re-delivered until the agent reports the result.
	if again := e.AgentStorageHeartbeat(ctx, ag.ID, AgentHeartbeatIn{}); again.Clean == nil || again.Clean.ID != id {
		t.Fatalf("pending clean should be re-sent: %+v", again)
	}
	done := e.AgentStorageHeartbeat(ctx, ag.ID, AgentHeartbeatIn{Clean: &runner.CleanResult{ID: id, FreedBytes: 42}})
	if done.Clean != nil {
		t.Fatalf("clean should be cleared after the result: %+v", done)
	}
	_ = e.Store.SetSetting(ctx, SettingCacheDays, "0")
	if p := e.Policy(ctx); p.CacheMaxAgeDays != 0 {
		t.Errorf("cache days 0 should disable age pruning, got %d", p.CacheMaxAgeDays)
	}
}
