// Package agent implements the remote Plumber agent.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"goosecicd/internal/runner"
	"goosecicd/internal/store"
)

// Config configures a remote agent.
type Config struct {
	Server    string // https://ci.example.com
	Token     string // registration token (gar_…) or saved agent token (gag_…)
	Name      string
	Labels    []string
	Capacity  int
	WorkDir   string
	TokenFile string
	Version   string
	Log       *slog.Logger
}

// Agent polls the server for work.
type Agent struct {
	cfg   Config
	token string
	http  *http.Client
}

// New creates an agent.
func New(cfg Config) *Agent {
	cfg.Server = strings.TrimRight(cfg.Server, "/")
	if cfg.Capacity < 1 {
		cfg.Capacity = 2
	}
	return &Agent{cfg: cfg, http: &http.Client{Timeout: 5 * time.Minute}}
}

func (a *Agent) req(ctx context.Context, method, path string, body io.Reader, ctype string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.cfg.Server+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return resp.StatusCode, fmt.Errorf("%s %s: HTTP %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
}

func (a *Agent) jsonReq(ctx context.Context, method, path string, in, out any) error {
	b, _ := json.Marshal(in)
	_, err := a.req(ctx, method, path, bytes.NewReader(b), "application/json", out)
	return err
}

// register obtains (or reuses) an agent token.
func (a *Agent) register(ctx context.Context) error {
	if b, err := os.ReadFile(a.cfg.TokenFile); err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "gag_") {
		a.token = strings.TrimSpace(string(b))
		if _, err := a.req(ctx, http.MethodPost, "/api/agent/heartbeat", nil, "", nil); err == nil {
			return nil
		}
	}
	if strings.HasPrefix(a.cfg.Token, "gag_") {
		a.token = a.cfg.Token
		return nil
	}
	a.token = a.cfg.Token
	executors := []string{"shell"}
	if runner.DockerAvailable() {
		executors = append(executors, "docker")
	}
	labels := append([]string{runtime.GOOS, runtime.GOARCH}, a.cfg.Labels...)
	if len(executors) > 1 {
		labels = append(labels, "docker")
	}
	var out struct {
		Token string `json:"token"`
	}
	err := a.jsonReq(ctx, http.MethodPost, "/api/agent/register", map[string]any{
		"name": a.cfg.Name, "labels": labels, "capacity": a.cfg.Capacity, "version": a.cfg.Version,
		"os": runtime.GOOS, "arch": runtime.GOARCH, "executors": executors,
	}, &out)
	if err != nil {
		return err
	}
	a.token = out.Token
	_ = os.MkdirAll(filepath.Dir(a.cfg.TokenFile), 0o700)
	return os.WriteFile(a.cfg.TokenFile, []byte(out.Token), 0o600)
}

// Run serves jobs until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	log := a.cfg.Log
	for {
		err := a.register(ctx)
		if err == nil {
			break
		}
		log.Error("register failed; retrying", "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
	log.Info("agent connected", "server", a.cfg.Server, "name", a.cfg.Name, "capacity", a.cfg.Capacity)
	r := &runner.Runner{WorkDir: a.cfg.WorkDir, Agent: a.cfg.Name}
	slots := make(chan struct{}, a.cfg.Capacity)
	go a.heartbeatLoop(ctx, r)
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case slots <- struct{}{}:
		}
		var as runner.Assignment
		code, err := a.req(ctx, http.MethodPost, "/api/agent/lease", nil, "", &as)
		if err != nil || code == http.StatusNoContent {
			<-slots
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				log.Warn("lease failed", "err", err)
				if code == http.StatusUnauthorized {
					_ = os.Remove(a.cfg.TokenFile)
					if rerr := a.register(ctx); rerr != nil {
						log.Error("re-register failed", "err", rerr)
					}
				}
				time.Sleep(backoff)
				if backoff < 30*time.Second {
					backoff *= 2
				}
			}
			continue
		}
		backoff = time.Second
		log.Info("job leased", "pipeline", as.Pipeline, "run", as.RunNumber, "job", as.Key)
		go func(as runner.Assignment) {
			defer func() { <-slots }()
			r.Execute(ctx, &as, &httpReporter{a: a})
			log.Info("job finished", "job", as.Key)
		}(as)
	}
}

// heartbeatLoop keeps the agent online and does disk housekeeping: it reports storage usage,
// applies the server's policy hourly and runs manual cleans the server asks for.
func (a *Agent) heartbeatLoop(ctx context.Context, r *runner.Runner) {
	log := a.cfg.Log
	var (
		mu                  sync.Mutex
		report              *runner.StorageReport
		lastClean, lastAuto *runner.CleanResult
	)
	var policy *runner.Policy // nil until a server that supports housekeeping replies
	cleaning := ""
	nextAuto := time.Now().Add(5 * time.Minute)
	nextReport := time.Now()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		if time.Now().After(nextReport) {
			nextReport = time.Now().Add(15 * time.Minute)
			go func() {
				rep := r.Storage(ctx)
				mu.Lock()
				report = &rep
				mu.Unlock()
			}()
		}
		mu.Lock()
		in := map[string]any{"storage": report, "clean": lastClean, "housekeep": lastAuto}
		mu.Unlock()
		var out struct {
			Housekeeping *runner.Policy       `json:"housekeeping"`
			Clean        *runner.CleanOptions `json:"clean"`
		}
		if err := a.jsonReq(ctx, http.MethodPost, "/api/agent/heartbeat", in, &out); err == nil {
			if out.Housekeeping != nil {
				policy = out.Housekeeping
			}
			mu.Lock()
			done := lastClean != nil && out.Clean != nil && lastClean.ID == out.Clean.ID
			mu.Unlock()
			if c := out.Clean; c != nil && c.ID != "" && c.ID != cleaning && !done {
				cleaning = c.ID
				log.Info("cleaning storage on request from the server")
				go func(o runner.CleanOptions) {
					res := r.Clean(ctx, o)
					rep := r.Storage(ctx)
					mu.Lock()
					lastClean, report = &res, &rep
					mu.Unlock()
					log.Info("storage clean finished", "freed", res.FreedBytes, "errors", len(res.Errors))
				}(*c)
			}
		}
		if policy != nil && time.Now().After(nextAuto) {
			nextAuto = time.Now().Add(time.Hour)
			p := *policy
			go func() {
				res := r.Housekeep(ctx, p)
				rep := r.Storage(ctx)
				mu.Lock()
				lastAuto, report = &res, &rep
				mu.Unlock()
				if res.FreedBytes > 0 {
					log.Info("housekeeping", "freed", res.FreedBytes, "details", strings.Join(res.Details, "; "))
				}
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// httpReporter implements runner.Reporter against the server API.
type httpReporter struct{ a *Agent }

func (h *httpReporter) path(jobID int64, p string) string {
	return fmt.Sprintf("/api/agent/jobs/%d/%s", jobID, p)
}

func (h *httpReporter) retry(ctx context.Context, f func() error) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = f(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(i+1) * time.Second):
		}
	}
	return err
}

func (h *httpReporter) Log(ctx context.Context, jobID int64, data []byte) error {
	return h.retry(ctx, func() error {
		_, err := h.a.req(ctx, http.MethodPost, h.path(jobID, "log"), bytes.NewReader(data), "text/plain", nil)
		return err
	})
}

func (h *httpReporter) Steps(ctx context.Context, jobID int64, s []store.StepState) error {
	return h.retry(ctx, func() error { return h.a.jsonReq(ctx, http.MethodPut, h.path(jobID, "steps"), s, nil) })
}

func (h *httpReporter) Artifact(ctx context.Context, jobID int64, p string, r io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.a.cfg.Server+h.path(jobID, "artifacts")+"?path="+url.QueryEscape(p), r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+h.a.token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := h.a.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("artifact upload: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (h *httpReporter) Tests(ctx context.Context, jobID int64, c []store.TestCase) error {
	return h.retry(ctx, func() error { return h.a.jsonReq(ctx, http.MethodPost, h.path(jobID, "tests"), c, nil) })
}

func (h *httpReporter) Heartbeat(ctx context.Context, jobID int64) (bool, error) {
	var out struct {
		Cancelled bool `json:"cancelled"`
	}
	err := h.a.jsonReq(ctx, http.MethodPost, h.path(jobID, "heartbeat"), nil, &out)
	return out.Cancelled, err
}

func (h *httpReporter) Complete(ctx context.Context, jobID int64, r runner.Result) error {
	return h.retry(ctx, func() error { return h.a.jsonReq(ctx, http.MethodPost, h.path(jobID, "complete"), r, nil) })
}
