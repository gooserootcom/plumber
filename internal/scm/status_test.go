package scm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderForRepo(t *testing.T) {
	cases := map[string]string{
		"https://github.com/acme/app.git":         "github",
		"git@github.com:acme/app.git":             "github",
		"ssh://git@gitlab.com:22/grp/sub/app.git": "gitlab",
		"https://gitlab.example.com/grp/app":      "gitlab",
		"https://bitbucket.org/ws/app.git":        "bitbucket",
		"https://codeberg.org/me/app.git":         "gitea",
		"https://git.example.com/me/app.git":      "",
		"not a url":                               "",
	}
	for in, want := range cases {
		if got := ProviderForRepo(in); got != want {
			t.Errorf("ProviderForRepo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRepoLocation(t *testing.T) {
	cases := []struct{ in, scheme, host, path string }{
		{"https://github.com/acme/app.git", "https", "github.com", "acme/app"},
		{"git@github.com:acme/app.git", "https", "github.com", "acme/app"},
		{"ssh://git@git.example.com:2222/grp/sub/app.git", "https", "git.example.com", "grp/sub/app"},
		{"http://gitea.local:3000/me/app/", "http", "gitea.local:3000", "me/app"},
		{"https://user:tok@gitlab.com/grp/app.git", "https", "gitlab.com", "grp/app"},
	}
	for _, c := range cases {
		s, h, p, err := repoLocation(c.in)
		if err != nil || s != c.scheme || h != c.host || p != c.path {
			t.Errorf("repoLocation(%q) = %q %q %q %v", c.in, s, h, p, err)
		}
	}
	if _, _, _, err := repoLocation("https://github.com/onlyowner"); err == nil {
		t.Error("expected error for a URL without owner/name")
	}
}

type captured struct {
	path, rawPath string
	header        http.Header
	body          map[string]string
}

func fakeAPI(t *testing.T, status int, reply string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.rawPath, c.header = r.URL.Path, r.URL.EscapedPath(), r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &c.body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestPostStatusProviders(t *testing.T) {
	st := CommitStatus{State: StateFailure, Context: "plumber/app", Description: "#3 failed: test: exit 2", TargetURL: "https://ci/runs/9"}
	cases := []struct {
		provider, repo, token        string
		wantPath, wantState          string
		authHeader, authValue, nameK string
	}{
		{"github", "https://github.com/acme/app.git", "ghp_x", "/repos/acme/app/statuses/abc123", "failure", "Authorization", "Bearer ghp_x", "context"},
		{"github", "https://github.com/acme/app.git", "x-access-token:ghp_y", "/repos/acme/app/statuses/abc123", "failure", "Authorization", "Bearer ghp_y", "context"},
		{"gitea", "https://codeberg.org/me/app.git", "tok", "/repos/me/app/statuses/abc123", "failure", "Authorization", "token tok", "context"},
		{"gitlab", "https://gitlab.com/grp/sub/app.git", "glpat", "/projects/grp%2Fsub%2Fapp/statuses/abc123", "failed", "Private-Token", "glpat", "name"},
		{"gitlab", "https://gitlab.com/grp/app.git", "oauth2:otok", "/projects/grp%2Fapp/statuses/abc123", "failed", "Authorization", "Bearer otok", "name"},
		{"bitbucket", "https://bitbucket.org/ws/app.git", "me:apppass", "/repositories/ws/app/commit/abc123/statuses/build", "FAILED", "Authorization", "Basic bWU6YXBwcGFzcw==", "name"},
		{"bitbucket", "https://bitbucket.org/ws/app.git", "repotoken", "/repositories/ws/app/commit/abc123/statuses/build", "FAILED", "Authorization", "Bearer repotoken", "name"},
	}
	for _, c := range cases {
		srv, got := fakeAPI(t, 201, "{}")
		err := PostStatus(context.Background(), StatusTarget{Provider: c.provider, APIURL: srv.URL, RepoURL: c.repo, SHA: "abc123", Token: c.token}, st)
		if err != nil {
			t.Errorf("%s: %v", c.provider, err)
			continue
		}
		if got.rawPath != c.wantPath {
			t.Errorf("%s: path %q, want %q", c.provider, got.rawPath, c.wantPath)
		}
		if got.body["state"] != c.wantState {
			t.Errorf("%s: state %q, want %q", c.provider, got.body["state"], c.wantState)
		}
		if v := got.header.Get(c.authHeader); v != c.authValue {
			t.Errorf("%s: %s = %q, want %q", c.provider, c.authHeader, v, c.authValue)
		}
		if got.body[c.nameK] != "plumber/app" {
			t.Errorf("%s: %s = %q", c.provider, c.nameK, got.body[c.nameK])
		}
		if got.body["description"] != st.Description {
			t.Errorf("%s: description %q", c.provider, got.body["description"])
		}
	}
}

func TestPostStatusInfersProviderAndReportsErrors(t *testing.T) {
	srv, got := fakeAPI(t, 422, `{"message":"No commit found for SHA"}`)
	err := PostStatus(context.Background(), StatusTarget{APIURL: srv.URL, RepoURL: "git@github.com:acme/app.git", SHA: "deadbeef", Token: "t"},
		CommitStatus{State: StateRunning, Context: "c"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 422") || !strings.Contains(err.Error(), "No commit found") {
		t.Fatalf("want HTTP 422 error, got %v", err)
	}
	if got.body["state"] != "pending" {
		t.Errorf("github running should map to pending, got %q", got.body["state"])
	}

	// Self-hosted host with no provider configured.
	err = PostStatus(context.Background(), StatusTarget{RepoURL: "https://git.example.com/a/b", SHA: "x", Token: "t"}, CommitStatus{State: StateSuccess})
	if err == nil || !strings.Contains(err.Error(), "commit_status.provider") {
		t.Fatalf("want provider hint, got %v", err)
	}
}

func TestPostStatusGitLabNoopTransition(t *testing.T) {
	srv, _ := fakeAPI(t, 400, `{"message":"Cannot transition status via :run from :running"}`)
	err := PostStatus(context.Background(), StatusTarget{Provider: "gitlab", APIURL: srv.URL, RepoURL: "https://gitlab.com/g/a", SHA: "x", Token: "t"},
		CommitStatus{State: StateRunning, Context: "c"})
	if err != nil {
		t.Fatalf("no-op transition should not be an error: %v", err)
	}
}

func TestAPIBaseDefaults(t *testing.T) {
	cases := []struct{ provider, scheme, host, want string }{
		{"github", "https", "github.com", "https://api.github.com"},
		{"github", "https", "ghe.corp.com", "https://ghe.corp.com/api/v3"},
		{"github", "https", "acme.ghe.com", "https://api.acme.ghe.com"},
		{"gitlab", "http", "gitlab.local:8080", "http://gitlab.local:8080/api/v4"},
		{"gitea", "https", "codeberg.org", "https://codeberg.org/api/v1"},
		{"bitbucket", "https", "bitbucket.org", "https://api.bitbucket.org/2.0"},
	}
	for _, c := range cases {
		if got := apiBase(c.provider, c.scheme, c.host); got != c.want {
			t.Errorf("apiBase(%s, %s) = %s, want %s", c.provider, c.host, got, c.want)
		}
	}
}

func TestBitbucketKeyAndTruncate(t *testing.T) {
	long := "plumber/" + strings.Repeat("x", 60)
	if k := bitbucketKey(long); len(k) > 40 || bitbucketKey(long) != k {
		t.Errorf("key %q (len %d) must be ≤40 and stable", k, len(k))
	}
	if bitbucketKey("plumber/app") != "plumber/app" {
		t.Error("short keys must be unchanged")
	}
	s := truncate(strings.Repeat("é", 100), 140)
	if len(s) > 140 || !strings.HasSuffix(s, "…") {
		t.Errorf("truncate produced %d bytes: %q", len(s), s)
	}
}
