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

	"goosecicd/internal/store"
)

type fakeGitHub struct {
	mu    sync.Mutex
	posts []map[string]string
	paths []string
	auth  []string
}

func (f *fakeGitHub) last() (map[string]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.posts) == 0 {
		return nil, 0
	}
	return f.posts[len(f.posts)-1], len(f.posts)
}

func newFakeGitHub(t *testing.T) (*fakeGitHub, *httptest.Server) {
	f := &fakeGitHub{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		f.mu.Lock()
		f.posts = append(f.posts, b)
		f.paths = append(f.paths, r.URL.Path)
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		w.WriteHeader(201)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func waitStatus(t *testing.T, f *fakeGitHub, state string) map[string]string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, _ := f.last(); b != nil && b["state"] == state {
			return b
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t.Fatalf("no %q status posted; got %v", state, f.posts)
	return nil
}

func TestCommitStatusReported(t *testing.T) {
	e, ctx := newTestEngine(t)
	f, srv := newFakeGitHub(t)
	enc, _ := e.Box.Seal("ghp_test")
	if err := e.Store.PutSecret(ctx, &store.Secret{Name: "GH_TOKEN", ValueEnc: enc}); err != nil {
		t.Fatal(err)
	}
	cfg := `
commit_status:
  api_url: ` + srv.URL + `
jobs:
  test:
    checkout: false
    steps: [echo ok]
`
	p := &store.Pipeline{Name: "app", Branch: "main", ConfigSource: "inline", Config: cfg,
		RepoURL: "https://github.com/acme/app.git", Credential: "GH_TOKEN"}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "pull_request", Actor: "t", Branch: "feature", Commit: "abc123"})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, e, run.ID, store.StatusSuccess)
	b := waitStatus(t, f, "success")
	if b["context"] != "plumber/app" || !strings.HasSuffix(b["target_url"], "/runs/"+itoa(run.ID)) || !strings.Contains(b["description"], "passed") {
		t.Errorf("unexpected final status %v", b)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.posts[0]["state"] != "pending" {
		t.Errorf("first status should be pending, got %v", f.posts[0])
	}
	for i, pth := range f.paths {
		if pth != "/repos/acme/app/statuses/abc123" || f.auth[i] != "Bearer ghp_test" {
			t.Errorf("post %d: %s %s", i, pth, f.auth[i])
		}
	}
	// pending (queued) + pending (running) + success at most; never duplicated.
	seen := map[string]bool{}
	for _, p := range f.posts {
		k := p["state"] + p["description"]
		if seen[k] {
			t.Errorf("duplicate status %v", p)
		}
		seen[k] = true
	}
}

func TestCommitStatusFailureCustomContextAndDisable(t *testing.T) {
	e, ctx := newTestEngine(t)
	f, srv := newFakeGitHub(t)
	enc, _ := e.Box.Seal("custom-token")
	_ = e.Store.PutSecret(ctx, &store.Secret{Name: "STATUS_TOKEN", ValueEnc: enc})
	cfg := `
commit_status:
  context: ci/tests
  provider: github
  api_url: ` + srv.URL + `
  token: ${{ secrets.STATUS_TOKEN }}
jobs:
  test:
    checkout: false
    steps: [exit 3]
`
	// SSH credential: only the explicit token can be used.
	p := &store.Pipeline{Name: "app2", Branch: "main", ConfigSource: "inline", Config: cfg, RepoURL: "git@github.com:acme/app.git"}
	_ = e.Store.CreatePipeline(ctx, p)
	run, _ := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "push", Actor: "t", Commit: "f00d"})
	waitRun(t, e, run.ID, store.StatusFailed)
	b := waitStatus(t, f, "failure")
	if b["context"] != "ci/tests" || !strings.Contains(b["description"], "failed") {
		t.Errorf("unexpected status %v", b)
	}
	f.mu.Lock()
	if f.auth[len(f.auth)-1] != "Bearer custom-token" {
		t.Errorf("auth = %q", f.auth[len(f.auth)-1])
	}
	f.mu.Unlock()

	_, before := f.last()
	off := &store.Pipeline{Name: "off", Branch: "main", ConfigSource: "inline", RepoURL: "https://github.com/acme/app.git", Credential: "STATUS_TOKEN",
		Config: "commit_status: false\njobs:\n  t:\n    checkout: false\n    steps: [echo ok]\n"}
	_ = e.Store.CreatePipeline(ctx, off)
	run2, _ := e.Trigger(ctx, TriggerRequest{PipelineID: off.ID, Trigger: "push", Actor: "t", Commit: "beef"})
	r2 := waitRun(t, e, run2.ID, store.StatusSuccess)
	if _, _, ok := e.statusTarget(ctx, r2); ok {
		t.Error("commit_status: false must disable reporting")
	}
	time.Sleep(500 * time.Millisecond)
	if _, after := f.last(); after != before {
		t.Errorf("commit_status: false still posted %d statuses", after-before)
	}
}

func itoa(i int64) string { b, _ := json.Marshal(i); return string(b) }
