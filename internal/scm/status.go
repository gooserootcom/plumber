package scm

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Commit status states, provider-neutral. They are mapped to each host's vocabulary.
const (
	StatePending   = "pending" // queued or waiting for approval
	StateRunning   = "running" // jobs are executing
	StateSuccess   = "success"
	StateFailure   = "failure"
	StateCancelled = "cancelled"
)

// CommitStatus is what gets reported on a commit (and therefore on its pull request).
type CommitStatus struct {
	State       string // one of the State* constants
	Context     string // stable check name, e.g. "plumber/backend-ci"
	Description string
	TargetURL   string
}

// StatusTarget says where to report.
type StatusTarget struct {
	Provider string // github | gitlab | gitea | bitbucket ("" = infer from RepoURL)
	APIURL   string // API base; "" = derived from RepoURL
	RepoURL  string // clone or web URL of the repository
	SHA      string
	Token    string // token, or "user:secret" (Bitbucket app passwords use basic auth)
}

// Providers that support commit statuses.
var StatusProviders = []string{"github", "gitlab", "gitea", "bitbucket"}

var statusClient = &http.Client{Timeout: 15 * time.Second}

// repoLocation splits a clone/web URL into scheme, API host and repository path.
func repoLocation(raw string) (scheme, host, path string, err error) {
	raw = strings.TrimSpace(raw)
	scheme = "https"
	if u, perr := url.Parse(raw); perr == nil && u.Scheme != "" && u.Host != "" {
		host = u.Host
		switch u.Scheme {
		case "http":
			scheme = "http"
		case "https":
		default: // ssh://, git:// — the API is served over https on the default port
			host = u.Hostname()
		}
		path = u.Path
	} else if at := strings.Index(raw, "@"); at >= 0 && strings.Contains(raw[at:], ":") {
		// scp-like: git@host:owner/repo.git
		rest := raw[at+1:]
		host, path, _ = strings.Cut(rest, ":")
	} else {
		return "", "", "", fmt.Errorf("cannot parse repository URL %q", redact(raw))
	}
	path = strings.Trim(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	host = strings.ToLower(host)
	if host == "" || !strings.Contains(path, "/") {
		return "", "", "", fmt.Errorf("repository URL %q has no owner/name path", redact(raw))
	}
	return scheme, host, path, nil
}

// ProviderForRepo guesses the Git host type from a repository URL ("" if unknown).
func ProviderForRepo(repoURL string) string {
	_, host, _, err := repoLocation(repoURL)
	if err != nil {
		return ""
	}
	h := host
	if i := strings.LastIndex(h, ":"); i >= 0 {
		h = h[:i]
	}
	switch {
	case h == "github.com" || strings.HasSuffix(h, ".github.com") || strings.HasSuffix(h, ".ghe.com"):
		return "github"
	case h == "gitlab.com" || strings.HasPrefix(h, "gitlab."):
		return "gitlab"
	case h == "bitbucket.org":
		return "bitbucket"
	case h == "codeberg.org" || h == "gitea.com" || strings.HasPrefix(h, "gitea.") || strings.HasPrefix(h, "forgejo."):
		return "gitea"
	}
	return ""
}

func apiBase(provider, scheme, host string) string {
	switch provider {
	case "github":
		if host == "github.com" {
			return "https://api.github.com"
		}
		if strings.HasSuffix(host, ".ghe.com") {
			return "https://api." + host
		}
		return scheme + "://" + host + "/api/v3"
	case "gitlab":
		return scheme + "://" + host + "/api/v4"
	case "gitea":
		return scheme + "://" + host + "/api/v1"
	case "bitbucket":
		return "https://api.bitbucket.org/2.0"
	}
	return ""
}

// splitToken returns the user part (may be "") and the secret part of a credential.
func splitToken(cred string) (user, secret string) {
	cred = strings.TrimSpace(cred)
	if a, b, ok := strings.Cut(cred, ":"); ok && !strings.Contains(a, "/") {
		return a, b
	}
	return "", cred
}

// PostStatus reports a commit status to the repository's Git host.
func PostStatus(ctx context.Context, t StatusTarget, s CommitStatus) error {
	if t.SHA == "" {
		return fmt.Errorf("no commit SHA")
	}
	if strings.TrimSpace(t.Token) == "" {
		return fmt.Errorf("no API token")
	}
	scheme, host, path, err := repoLocation(t.RepoURL)
	if err != nil {
		return err
	}
	provider := strings.ToLower(t.Provider)
	if provider == "" {
		provider = ProviderForRepo(t.RepoURL)
	}
	if provider == "" {
		return fmt.Errorf("cannot tell which Git host %s is; set commit_status.provider (%s)", host, strings.Join(StatusProviders, ", "))
	}
	base := strings.TrimRight(t.APIURL, "/")
	if base == "" {
		base = apiBase(provider, scheme, host)
	}
	if base == "" {
		return fmt.Errorf("unsupported commit status provider %q (%s)", provider, strings.Join(StatusProviders, ", "))
	}
	user, secret := splitToken(t.Token)
	desc := truncate(s.Description, 140)

	var endpoint string
	var body any
	hdr := http.Header{}
	switch provider {
	case "github", "gitea":
		state := map[string]string{StatePending: "pending", StateRunning: "pending", StateSuccess: "success",
			StateFailure: "failure", StateCancelled: "error"}[s.State]
		endpoint = fmt.Sprintf("%s/repos/%s/statuses/%s", base, path, url.PathEscape(t.SHA))
		body = map[string]string{"state": state, "context": s.Context, "description": desc, "target_url": s.TargetURL}
		if provider == "github" {
			hdr.Set("Authorization", "Bearer "+secret)
			hdr.Set("Accept", "application/vnd.github+json")
			hdr.Set("X-GitHub-Api-Version", "2022-11-28")
		} else {
			hdr.Set("Authorization", "token "+secret)
		}
	case "gitlab":
		state := map[string]string{StatePending: "pending", StateRunning: "running", StateSuccess: "success",
			StateFailure: "failed", StateCancelled: "canceled"}[s.State]
		endpoint = fmt.Sprintf("%s/projects/%s/statuses/%s", base, url.PathEscape(path), url.PathEscape(t.SHA))
		body = map[string]string{"state": state, "name": s.Context, "description": desc, "target_url": s.TargetURL}
		if user == "oauth2" {
			hdr.Set("Authorization", "Bearer "+secret)
		} else {
			hdr.Set("PRIVATE-TOKEN", secret)
		}
	case "bitbucket":
		state := map[string]string{StatePending: "INPROGRESS", StateRunning: "INPROGRESS", StateSuccess: "SUCCESSFUL",
			StateFailure: "FAILED", StateCancelled: "STOPPED"}[s.State]
		endpoint = fmt.Sprintf("%s/repositories/%s/commit/%s/statuses/build", base, path, url.PathEscape(t.SHA))
		body = map[string]string{"key": bitbucketKey(s.Context), "state": state, "name": s.Context, "description": desc, "url": s.TargetURL}
		if user != "" && user != "x-access-token" && user != "x-token-auth" {
			hdr.Set("Authorization", "Basic "+basic(user, secret))
		} else {
			hdr.Set("Authorization", "Bearer "+secret)
		}
	default:
		return fmt.Errorf("unsupported commit status provider %q (%s)", provider, strings.Join(StatusProviders, ", "))
	}

	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header = hdr
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Plumber")
	resp, err := statusClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %s", provider, redact(err.Error()))
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 300 {
		return nil
	}
	// GitLab refuses no-op transitions (e.g. running -> running); the status is already right.
	if provider == "gitlab" && resp.StatusCode == http.StatusBadRequest && bytes.Contains(msg, []byte("Cannot transition status")) {
		return nil
	}
	return fmt.Errorf("%s API: HTTP %d: %s", provider, resp.StatusCode, truncate(strings.TrimSpace(string(msg)), 300))
}

// bitbucketKey keeps the key within Bitbucket's 40 character limit.
func bitbucketKey(ctx string) string {
	if len(ctx) <= 40 {
		return ctx
	}
	sum := sha1.Sum([]byte(ctx))
	return ctx[:27] + "-" + hex.EncodeToString(sum[:])[:12]
}

func basic(user, pass string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - 3                           // room for the 3-byte ellipsis
	for cut > 0 && (s[cut]&0xC0) == 0x80 { // don't split a UTF-8 sequence
		cut--
	}
	return s[:cut] + "…"
}
