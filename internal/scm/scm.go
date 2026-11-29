// Package scm talks to git remotes and normalises webhook payloads.
package scm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// authURL injects a token credential into an https URL; returns extra env for SSH keys.
func authURL(raw, cred, tmp string) (string, []string, func()) {
	cleanup := func() {}
	cred = strings.TrimSpace(cred)
	if cred == "" {
		return raw, nil, cleanup
	}
	if strings.Contains(cred, "PRIVATE KEY") {
		f := filepath.Join(tmp, "key")
		_ = os.WriteFile(f, []byte(cred+"\n"), 0o600)
		return raw, []string{"GIT_SSH_COMMAND=ssh -i " + f + " -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new"}, func() { os.Remove(f) }
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return raw, nil, cleanup
	}
	user, pass := "x-access-token", cred
	if a, b, ok := strings.Cut(cred, ":"); ok {
		user, pass = a, b
	}
	u.User = url.UserPassword(user, pass)
	return u.String(), nil, cleanup
}

func git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// Commit summarises the fetched revision.
type Commit struct {
	SHA     string
	Message string
	Author  string
}

// FetchFile shallow-fetches ref and returns the file content plus commit info.
// If sha is non-empty that exact commit is fetched.
func FetchFile(ctx context.Context, repo, ref, sha, path, cred string) ([]byte, Commit, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	tmp, err := os.MkdirTemp("", "goose-scm-")
	if err != nil {
		return nil, Commit{}, err
	}
	defer os.RemoveAll(tmp)
	remote, env, done := authURL(repo, cred, tmp)
	defer done()
	dir := filepath.Join(tmp, "repo")
	if _, err := git(ctx, "", env, "init", "-q", dir); err != nil {
		return nil, Commit{}, fmt.Errorf("git init: %w", err)
	}
	target := sha
	if target == "" {
		target = ref
	}
	if target == "" {
		target = "HEAD"
	}
	if out, err := git(ctx, dir, env, "fetch", "-q", "--depth", "1", remote, target); err != nil {
		return nil, Commit{}, fmt.Errorf("fetch %s@%s: %s", redact(repo), target, redact(out))
	}
	content, err := git(ctx, dir, env, "show", "FETCH_HEAD:"+strings.TrimPrefix(path, "/"))
	if err != nil {
		// plumber.yml and plumber.yaml are interchangeable: try the other spelling.
		alt := ""
		switch {
		case strings.HasSuffix(path, ".yml"):
			alt = strings.TrimSuffix(path, ".yml") + ".yaml"
		case strings.HasSuffix(path, ".yaml"):
			alt = strings.TrimSuffix(path, ".yaml") + ".yml"
		}
		if alt != "" {
			content, err = git(ctx, dir, env, "show", "FETCH_HEAD:"+strings.TrimPrefix(alt, "/"))
		}
	}
	if err != nil {
		return nil, Commit{}, fmt.Errorf("%s not found at %s", path, target)
	}
	info, _ := git(ctx, dir, env, "log", "-1", "--format=%H%x00%an%x00%s", "FETCH_HEAD")
	parts := strings.SplitN(info, "\x00", 3)
	c := Commit{}
	if len(parts) == 3 {
		c = Commit{SHA: parts[0], Author: parts[1], Message: parts[2]}
	}
	return []byte(content + "\n"), c, nil
}

// LsRemote returns the head commit of a branch.
func LsRemote(ctx context.Context, repo, branch, cred string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	tmp, err := os.MkdirTemp("", "goose-ls-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	remote, env, done := authURL(repo, cred, tmp)
	defer done()
	ref := "HEAD"
	if branch != "" {
		ref = "refs/heads/" + branch
	}
	out, err := git(ctx, "", env, "ls-remote", remote, ref)
	if err != nil {
		return "", fmt.Errorf("ls-remote: %s", redact(out))
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return "", fmt.Errorf("branch %s not found", branch)
	}
	return f[0], nil
}

var credInURL = regexp.MustCompile(`(https?://)[^/@\s]+@`)

// redact strips credentials embedded in URLs.
func redact(s string) string { return credInURL.ReplaceAllString(s, "$1") }

// Event is a normalised webhook event.
type Event struct {
	Provider string   `json:"provider"`
	Kind     string   `json:"kind"` // push | tag | pull_request | ping
	Repo     []string `json:"repo"` // clone URLs for matching
	Branch   string   `json:"branch"`
	Tag      string   `json:"tag"`
	SHA      string   `json:"sha"`
	Message  string   `json:"message"`
	Actor    string   `json:"actor"`
	Files    []string `json:"files"`
	PRNumber int      `json:"pr_number"`
	PRAction string   `json:"pr_action"`
	Deleted  bool     `json:"deleted"`
}

// DetectProvider infers the webhook source from headers.
func DetectProvider(h http.Header) string {
	switch {
	case h.Get("X-GitHub-Event") != "":
		return "github"
	case h.Get("X-Gitea-Event") != "" || h.Get("X-Gogs-Event") != "":
		return "gitea"
	case h.Get("X-Gitlab-Event") != "":
		return "gitlab"
	case h.Get("X-Event-Key") != "":
		return "bitbucket"
	}
	return "generic"
}

// ParseWebhook normalises a webhook body.
func ParseWebhook(provider string, h http.Header, body []byte) (*Event, error) {
	switch provider {
	case "github", "gitea":
		return parseGitHub(provider, h, body)
	case "gitlab":
		return parseGitLab(h, body)
	case "bitbucket":
		return parseBitbucket(h, body)
	}
	var g struct {
		Branch  string   `json:"branch"`
		Tag     string   `json:"tag"`
		Commit  string   `json:"commit"`
		Message string   `json:"message"`
		Actor   string   `json:"actor"`
		Files   []string `json:"files"`
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &g); err != nil {
			return nil, fmt.Errorf("generic webhook expects JSON {branch, commit, ...}: %w", err)
		}
	}
	kind := "push"
	if g.Tag != "" {
		kind = "tag"
	}
	return &Event{Provider: "generic", Kind: kind, Branch: g.Branch, Tag: g.Tag, SHA: g.Commit, Message: g.Message, Actor: g.Actor, Files: g.Files}, nil
}

func refParts(ref string) (branch, tag string) {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return strings.TrimPrefix(ref, "refs/heads/"), ""
	case strings.HasPrefix(ref, "refs/tags/"):
		return "", strings.TrimPrefix(ref, "refs/tags/")
	}
	return ref, ""
}

type ghCommit struct {
	ID       string   `json:"id"`
	Message  string   `json:"message"`
	Added    []string `json:"added"`
	Modified []string `json:"modified"`
	Removed  []string `json:"removed"`
}

func parseGitHub(provider string, h http.Header, body []byte) (*Event, error) {
	kind := h.Get("X-GitHub-Event")
	if kind == "" {
		kind = firstNonEmpty(h.Get("X-Gitea-Event"), h.Get("X-Gogs-Event"))
	}
	var p struct {
		Ref        string     `json:"ref"`
		After      string     `json:"after"`
		Deleted    bool       `json:"deleted"`
		Commits    []ghCommit `json:"commits"`
		HeadCommit *ghCommit  `json:"head_commit"`
		Pusher     struct {
			Name     string `json:"name"`
			Username string `json:"username"`
		} `json:"pusher"`
		Sender struct {
			Login string `json:"login"`
		} `json:"sender"`
		Repository struct {
			CloneURL string `json:"clone_url"`
			SSHURL   string `json:"ssh_url"`
			HTMLURL  string `json:"html_url"`
		} `json:"repository"`
		Action      string `json:"action"`
		Number      int    `json:"number"`
		PullRequest struct {
			Title string `json:"title"`
			Head  struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, err
	}
	e := &Event{Provider: provider, Repo: []string{p.Repository.CloneURL, p.Repository.SSHURL, p.Repository.HTMLURL},
		Actor: firstNonEmpty(p.Sender.Login, p.Pusher.Username, p.Pusher.Name)}
	switch kind {
	case "ping":
		e.Kind = "ping"
	case "push":
		e.Branch, e.Tag = refParts(p.Ref)
		e.Kind = "push"
		if e.Tag != "" {
			e.Kind = "tag"
		}
		e.SHA, e.Deleted = p.After, p.Deleted
		if p.HeadCommit != nil {
			e.Message = p.HeadCommit.Message
		}
		e.Files = filesOf(p.Commits)
	case "pull_request":
		e.Kind = "pull_request"
		e.Branch, e.SHA, e.Message = p.PullRequest.Head.Ref, p.PullRequest.Head.SHA, p.PullRequest.Title
		e.PRNumber, e.PRAction = p.Number, p.Action
	default:
		e.Kind = kind
	}
	return e, nil
}

func filesOf(cs []ghCommit) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range cs {
		for _, l := range [][]string{c.Added, c.Modified, c.Removed} {
			for _, f := range l {
				if !seen[f] {
					seen[f] = true
					out = append(out, f)
				}
			}
		}
	}
	return out
}

func parseGitLab(h http.Header, body []byte) (*Event, error) {
	var p struct {
		ObjectKind  string     `json:"object_kind"`
		Ref         string     `json:"ref"`
		After       string     `json:"after"`
		CheckoutSHA string     `json:"checkout_sha"`
		UserName    string     `json:"user_username"`
		Commits     []ghCommit `json:"commits"`
		Project     struct {
			HTTPURL string `json:"git_http_url"`
			SSHURL  string `json:"git_ssh_url"`
			WebURL  string `json:"web_url"`
		} `json:"project"`
		User struct {
			Username string `json:"username"`
		} `json:"user"`
		Attrs struct {
			IID          int    `json:"iid"`
			Action       string `json:"action"`
			Title        string `json:"title"`
			SourceBranch string `json:"source_branch"`
			LastCommit   struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, err
	}
	e := &Event{Provider: "gitlab", Repo: []string{p.Project.HTTPURL, p.Project.SSHURL, p.Project.WebURL}, Actor: firstNonEmpty(p.UserName, p.User.Username)}
	switch p.ObjectKind {
	case "push", "tag_push":
		e.Branch, e.Tag = refParts(p.Ref)
		e.Kind = "push"
		if e.Tag != "" {
			e.Kind = "tag"
		}
		e.SHA = firstNonEmpty(p.CheckoutSHA, p.After)
		e.Deleted = strings.Trim(p.After, "0") == ""
		if n := len(p.Commits); n > 0 {
			e.Message = p.Commits[n-1].Message
		}
		e.Files = filesOf(p.Commits)
	case "merge_request":
		e.Kind = "pull_request"
		e.Branch, e.SHA, e.Message = p.Attrs.SourceBranch, p.Attrs.LastCommit.ID, p.Attrs.Title
		e.PRNumber, e.PRAction = p.Attrs.IID, p.Attrs.Action
		if e.PRAction == "open" {
			e.PRAction = "opened"
		}
		if e.PRAction == "update" {
			e.PRAction = "synchronize"
		}
	default:
		e.Kind = p.ObjectKind
	}
	return e, nil
}

func parseBitbucket(h http.Header, body []byte) (*Event, error) {
	var p struct {
		Actor struct {
			Nickname string `json:"nickname"`
		} `json:"actor"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		Push struct {
			Changes []struct {
				New *struct {
					Type   string `json:"type"`
					Name   string `json:"name"`
					Target struct {
						Hash    string `json:"hash"`
						Message string `json:"message"`
					} `json:"target"`
				} `json:"new"`
			} `json:"changes"`
		} `json:"push"`
		PullRequest struct {
			ID     int    `json:"id"`
			Title  string `json:"title"`
			Source struct {
				Branch struct {
					Name string `json:"name"`
				} `json:"branch"`
				Commit struct {
					Hash string `json:"hash"`
				} `json:"commit"`
			} `json:"source"`
		} `json:"pullrequest"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, err
	}
	full := p.Repository.FullName
	e := &Event{Provider: "bitbucket", Actor: p.Actor.Nickname,
		Repo: []string{"https://bitbucket.org/" + full + ".git", "git@bitbucket.org:" + full + ".git", "https://bitbucket.org/" + full}}
	key := h.Get("X-Event-Key")
	switch {
	case key == "repo:push":
		e.Kind = "push"
		for _, c := range p.Push.Changes {
			if c.New == nil {
				e.Deleted = true
				continue
			}
			e.SHA, e.Message = c.New.Target.Hash, c.New.Target.Message
			if c.New.Type == "tag" {
				e.Kind, e.Tag = "tag", c.New.Name
			} else {
				e.Branch = c.New.Name
			}
		}
	case strings.HasPrefix(key, "pullrequest:"):
		e.Kind = "pull_request"
		e.Branch, e.SHA, e.Message = p.PullRequest.Source.Branch.Name, p.PullRequest.Source.Commit.Hash, p.PullRequest.Title
		e.PRNumber, e.PRAction = p.PullRequest.ID, strings.TrimPrefix(key, "pullrequest:")
		if e.PRAction == "created" {
			e.PRAction = "opened"
		}
		if e.PRAction == "updated" {
			e.PRAction = "synchronize"
		}
	default:
		e.Kind = key
	}
	return e, nil
}

// NormalizeRepo reduces a clone/web URL to host/owner/name for matching.
func NormalizeRepo(u string) string {
	u = strings.TrimSpace(strings.ToLower(u))
	u = strings.TrimSuffix(strings.TrimSuffix(u, "/"), ".git")
	if strings.HasPrefix(u, "git@") {
		u = strings.Replace(strings.TrimPrefix(u, "git@"), ":", "/", 1)
	}
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if i := strings.Index(u, "@"); i >= 0 && i < strings.Index(u+"/", "/") {
		u = u[i+1:]
	}
	return u
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
