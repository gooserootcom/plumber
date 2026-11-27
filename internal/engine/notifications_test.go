package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"goosecicd/internal/notify"
	"goosecicd/internal/store"
)

// hookRecorder collects webhook payloads: {"event": "run.x", "run": {...}}.
type hookRecorder struct {
	mu   sync.Mutex
	got  []string // "<source>:<event>:<status>"
	srv  *httptest.Server
	path string
}

func newHookRecorder(t *testing.T) *hookRecorder {
	h := &hookRecorder{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m struct {
			Event string         `json:"event"`
			Run   notify.Message `json:"run"`
		}
		_ = json.Unmarshal(b, &m)
		h.mu.Lock()
		h.got = append(h.got, strings.TrimPrefix(r.URL.Path, "/")+":"+m.Event+":"+m.Run.Status+":"+m.Run.Job)
		h.mu.Unlock()
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hookRecorder) waitFor(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		have := map[string]bool{}
		for _, g := range h.got {
			have[g] = true
		}
		h.mu.Unlock()
		missing := false
		for _, w := range want {
			missing = missing || !have[w]
		}
		if !missing {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t.Fatalf("notifications = %v, want %v", h.got, want)
}

func (h *hookRecorder) snapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.got...)
}

func TestNotificationRulesAndEvents(t *testing.T) {
	e, ctx := newTestEngine(t)
	h := newHookRecorder(t)

	if _, err := e.SaveNotificationRules(ctx, []notify.Rule{
		{Name: "all", Enabled: true, Channel: "webhook", Target: h.srv.URL + "/all", Events: []string{"started", "approval", "success", "failure"}},
		{Name: "other-pipeline", Enabled: true, Channel: "webhook", Target: h.srv.URL + "/other", Events: []string{"always"}, Pipelines: []string{"other-*"}},
		{Name: "paused", Enabled: false, Channel: "webhook", Target: h.srv.URL + "/paused", Events: []string{"always"}},
		{Name: "release-branch", Enabled: true, Channel: "webhook", Target: h.srv.URL + "/release", Events: []string{"always"}, Branches: []string{"release/*"}},
		{Name: "via-secret", Enabled: true, Channel: "webhook", Target: "${{ secrets.HOOK }}", Events: []string{"approval"}},
	}); err != nil {
		t.Fatal(err)
	}
	// Rules are stored encrypted.
	if raw := e.Store.Setting(ctx, notifyRulesKey); strings.Contains(raw, h.srv.URL) {
		t.Fatal("notification rules must be sealed at rest")
	}
	enc, _ := e.Box.Seal(h.srv.URL + "/secret")
	if err := e.Store.PutSecret(ctx, &store.Secret{Name: "HOOK", ValueEnc: enc}); err != nil {
		t.Fatal(err)
	}

	cfg := `
jobs:
  gate:
    approval: { message: "ship?" }
    steps: [echo shipped]
notify:
  - webhook: ` + h.srv.URL + `/yaml
    on: [started, approval]
`
	p := &store.Pipeline{Name: "app", Branch: "main", ConfigSource: "inline", Config: cfg}
	_ = e.Store.CreatePipeline(ctx, p)
	run, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t"})
	waitRun(t, e, run.ID, store.StatusWaiting)
	h.waitFor(t, "all:run.started:running:", "all:run.waiting:waiting:gate", "yaml:run.started:running:", "yaml:run.waiting:waiting:gate", "secret:run.waiting:waiting:gate")

	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	if err := e.Approve(ctx, jobs[0].ID, &store.User{Username: "a", Role: store.RoleAdmin}, true, ""); err != nil {
		t.Fatal(err)
	}
	waitRun(t, e, run.ID, store.StatusSuccess)
	h.waitFor(t, "all:run.finished:success:")
	time.Sleep(500 * time.Millisecond) // let any stray deliveries land

	count := map[string]int{}
	for _, g := range h.snapshot() {
		count[strings.SplitN(g, ":", 2)[0]]++
		count[g]++
	}
	if count["all:run.started:running:"] != 1 {
		t.Errorf("started must fire once per run (not again after approval): %v", h.snapshot())
	}
	for _, src := range []string{"other", "paused", "release"} {
		if count[src] > 0 {
			t.Errorf("rule %q should not have fired: %v", src, h.snapshot())
		}
	}
	if count["yaml"] != 2 {
		t.Errorf("pipeline notify on [started, approval] fired %d times: %v", count["yaml"], h.snapshot())
	}
}

func TestTestNotification(t *testing.T) {
	e, ctx := newTestEngine(t)
	h := newHookRecorder(t)
	if err := e.TestNotification(ctx, notify.Rule{Name: "t", Channel: "webhook", Target: h.srv.URL + "/test"}); err != nil {
		t.Fatal(err)
	}
	h.waitFor(t, "test:run.finished:failed:")
	if err := e.TestNotification(ctx, notify.Rule{Name: "t", Channel: "webhook", Target: "${{ secrets.MISSING }}"}); err == nil {
		t.Error("an unresolved secret target should fail the test")
	}
}
