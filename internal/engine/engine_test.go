package engine

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goosecicd/internal/logs"
	"goosecicd/internal/secrets"
	"goosecicd/internal/store"
)

func newTestEngine(t *testing.T) (*Engine, context.Context) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "goose.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	lg, _ := logs.New(filepath.Join(dir, "logs"))
	box, _ := secrets.New(make([]byte, 32))
	e := New(st, lg, box, dir, filepath.Join(dir, "work"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.Start(ctx)
	if err := e.StartBuiltinAgent(ctx, "test-agent", 4, nil, "test"); err != nil {
		t.Fatal(err)
	}
	return e, ctx
}

func waitRun(t *testing.T, e *Engine, id int64, want ...string) *store.Run {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		r, err := e.Store.GetRun(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if r.Status == w {
				return r
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	r, _ := e.Store.GetRun(context.Background(), id)
	jobs, _ := e.Store.RunJobs(context.Background(), id)
	for _, j := range jobs {
		b, _ := e.Logs.Read(j.ID, 0)
		t.Logf("job %s: %s %s\n%s", j.Key, j.Status, j.Error, b)
	}
	t.Fatalf("run %d status %s, want %v", id, r.Status, want)
	return nil
}

const testConfig = `
name: e2e
params:
  - { name: greeting, default: hello }
  - { name: token, type: secret }
env: { APP: goose }
jobs:
  build:
    matrix: { os: [a, b] }
    steps:
      - echo "${{ params.greeting }} from $MATRIX_OS $APP"
      - run: |
          mkdir -p dist reports
          echo "artifact-${{ matrix.os }}" > dist/out-${{ matrix.os }}.txt
          echo "version=1.2.$GOOSE_RUN_NUMBER" >> $GOOSE_OUTPUT
          echo "EXPORTED=yes" >> $GOOSE_ENV
          cat > reports/junit.xml <<'XML'
          <testsuite name="unit"><testcase name="ok"/><testcase name="skip"><skipped/></testcase></testsuite>
          XML
      - test "$EXPORTED" = yes
      - echo "secret=$PARAM_TOKEN"
    artifacts: [dist/*.txt]
    tests: [reports/*.xml]
  deploy:
    needs: [build]
    if: branch == 'main'
    steps:
      - test "${{ needs.build.outputs.version }}" = "1.2.${{ run.number }}"
  skipped:
    needs: [build]
    if: branch == 'nope'
    steps: [exit 1]
  flaky:
    retry: 1
    steps:
      - run: |
          if [ "$GOOSE_ATTEMPT" = 1 ]; then exit 3; fi
          echo "second attempt ok"
`

func TestEndToEnd(t *testing.T) {
	e, ctx := newTestEngine(t)
	p := &store.Pipeline{Name: "e2e", Branch: "main", ConfigSource: "inline", ConfigPath: "goose.yml", Config: testConfig}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "tester", Params: map[string]string{"token": "s3cr3t-value"}})
	if err != nil {
		t.Fatal(err)
	}
	if run.Error != "" {
		t.Fatal(run.Error)
	}
	r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed)
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	got := map[string]string{}
	for _, j := range jobs {
		got[j.Key] = j.Status
	}
	if r.Status != store.StatusSuccess {
		for _, j := range jobs {
			b, _ := e.Logs.Read(j.ID, 0)
			t.Logf("%s %s %s\n%s", j.Key, j.Status, j.Error, b)
		}
		t.Fatalf("run failed: %s %v", r.Error, got)
	}
	want := map[string]string{"build (os=a)": "success", "build (os=b)": "success", "deploy": "success", "skipped": "skipped", "flaky": "success"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("job %s = %s, want %s", k, got[k], v)
		}
	}
	arts, _ := e.Store.RunArtifacts(ctx, run.ID)
	if len(arts) != 2 {
		t.Errorf("artifacts = %d, want 2", len(arts))
	}
	tests, _ := e.Store.RunTests(ctx, run.ID)
	if len(tests) != 4 {
		t.Errorf("tests = %d, want 4", len(tests))
	}
	for _, j := range jobs {
		if strings.HasPrefix(j.Key, "build") {
			b, _ := e.Logs.Read(j.ID, 0)
			if strings.Contains(string(b), "s3cr3t-value") {
				t.Errorf("secret leaked in log of %s", j.Key)
			}
			if !strings.Contains(string(b), "secret=****") {
				t.Errorf("expected masked secret in log:\n%s", b)
			}
		}
		if j.Key == "flaky" && j.Attempt != 2 {
			t.Errorf("flaky attempt = %d", j.Attempt)
		}
	}
}

func TestFailureAndApproval(t *testing.T) {
	e, ctx := newTestEngine(t)
	cfg := `
jobs:
  test: { steps: [exit 2] }
  cleanup:
    needs: test
    if: always()
    steps: [echo cleanup]
  after:
    needs: test
    steps: [echo never]
`
	p := &store.Pipeline{Name: "fail", Branch: "main", ConfigSource: "inline", Config: cfg}
	_ = e.Store.CreatePipeline(ctx, p)
	run, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t"})
	r := waitRun(t, e, run.ID, store.StatusFailed, store.StatusSuccess)
	if r.Status != store.StatusFailed {
		t.Fatalf("want failed, got %s", r.Status)
	}
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	for _, j := range jobs {
		want := map[string]string{"test": "failed", "cleanup": "success", "after": "skipped"}[j.Key]
		if j.Status != want {
			t.Errorf("%s = %s want %s", j.Key, j.Status, want)
		}
	}

	cfg2 := `
jobs:
  gate:
    approval: { message: "ship?", approvers: [maintainer] }
    steps: [echo shipped]
`
	p2 := &store.Pipeline{Name: "gate", Branch: "main", ConfigSource: "inline", Config: cfg2}
	_ = e.Store.CreatePipeline(ctx, p2)
	run2, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p2.ID, Trigger: "manual", Actor: "t"})
	waitRun(t, e, run2.ID, store.StatusWaiting)
	jobs, _ = e.Store.RunJobs(ctx, run2.ID)
	dev := &store.User{Username: "dev", Role: store.RoleDeveloper}
	if err := e.Approve(ctx, jobs[0].ID, dev, true, ""); err == nil {
		t.Fatal("developer must not approve a maintainer gate")
	}
	if err := e.Approve(ctx, jobs[0].ID, &store.User{Username: "m", Role: store.RoleMaintainer}, true, "lgtm"); err != nil {
		t.Fatal(err)
	}
	waitRun(t, e, run2.ID, store.StatusSuccess)
}

func TestCancel(t *testing.T) {
	e, ctx := newTestEngine(t)
	p := &store.Pipeline{Name: "slow", Branch: "main", ConfigSource: "inline", Config: "jobs:\n  sleep: { steps: [sleep 60] }\n"}
	_ = e.Store.CreatePipeline(ctx, p)
	run, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t"})
	waitRun(t, e, run.ID, store.StatusRunning)
	time.Sleep(time.Second)
	if err := e.CancelRun(ctx, run.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		jobs, _ := e.Store.RunJobs(ctx, run.ID)
		if jobs[0].Status == store.StatusCancelled {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("job not cancelled")
}
