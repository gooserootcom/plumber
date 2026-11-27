// Package jenkins is Plumber's bridge to the Jenkins plugin ecosystem.
//
// Plumber does not load Jenkins plugin JARs itself (they need the Jenkins
// runtime). Instead a Jenkins controller, either managed by Plumber in Docker
// or an existing one, acts as a plugin host. A `uses: jenkins` step becomes
// a throw-away Pipeline job that runs on the Plumber job's own workspace, with
// its console streamed back into the Plumber log and its result mapped to the step.
package jenkins

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config describes how to reach the Jenkins controller.
type Config struct {
	URL   string `json:"url"`
	User  string `json:"user"`
	Token string `json:"token"` // API token or password
	// PathMap rewrites agent workspace paths to the controller's view
	// ("/host/work=/var/goose/work"). Empty means identical paths.
	PathMap string `json:"path_map,omitempty"`
	// Node is the Jenkins label to run on (default: built-in controller).
	Node string `json:"node,omitempty"`
}

// Client talks to the Jenkins REST API.
type Client struct {
	cfg  Config
	http *http.Client

	mu    sync.Mutex
	crumb [2]string
}

// New creates a client.
func New(cfg Config) *Client {
	jar, _ := cookiejar.New(nil)
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	return &Client{cfg: cfg, http: &http.Client{Timeout: 60 * time.Second, Jar: jar}}
}

// Config returns the client configuration.
func (c *Client) Config() Config { return c.cfg }

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, ctype string) (*http.Response, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var rdr io.Reader
		var buf []byte
		if body != nil {
			b, err := io.ReadAll(body)
			if err != nil {
				return nil, err
			}
			buf = b
			rdr = bytes.NewReader(buf)
		}
		u := path
		if !strings.HasPrefix(u, "http") {
			u = c.cfg.URL + path
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rdr)
		if err != nil {
			return nil, err
		}
		if c.cfg.User != "" {
			req.SetBasicAuth(c.cfg.User, c.cfg.Token)
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		if method != http.MethodGet {
			if field, val := c.getCrumb(ctx); field != "" {
				req.Header.Set(field, val)
			}
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		// Expired/invalid crumb: refresh once and retry.
		if resp.StatusCode == http.StatusForbidden && method != http.MethodGet && attempt == 0 {
			resp.Body.Close()
			c.mu.Lock()
			c.crumb = [2]string{}
			c.mu.Unlock()
			if buf != nil {
				body = bytes.NewReader(buf)
			}
			continue
		}
		return resp, nil
	}
	return nil, fmt.Errorf("jenkins: request failed after crumb refresh")
}

func (c *Client) getCrumb(ctx context.Context) (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.crumb[0] != "" {
		return c.crumb[0], c.crumb[1]
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL+"/crumbIssuer/api/json", nil)
	if c.cfg.User != "" {
		req.SetBasicAuth(c.cfg.User, c.cfg.Token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "" // CSRF protection disabled or token auth
	}
	var v struct {
		Crumb             string `json:"crumb"`
		CrumbRequestField string `json:"crumbRequestField"`
	}
	if json.NewDecoder(resp.Body).Decode(&v) == nil {
		c.crumb = [2]string{v.CrumbRequestField, v.Crumb}
	}
	return c.crumb[0], c.crumb[1]
}

func expect(resp *http.Response, codes ...int) error {
	for _, c := range codes {
		if resp.StatusCode == c {
			return nil
		}
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("jenkins: %s %s: HTTP %d: %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, strings.TrimSpace(stripTags(string(b))))
}

// Info is basic controller information.
type Info struct {
	Version   string `json:"version"`
	Mode      string `json:"mode"`
	Executors int    `json:"executors"`
	Plugins   int    `json:"plugins"`
	Pipeline  bool   `json:"pipeline"` // workflow-aggregator present
}

// Ping returns controller info, failing if unreachable or unauthorised.
func (c *Client) Ping(ctx context.Context) (*Info, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/json?tree=mode,numExecutors", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := expect(resp, 200); err != nil {
		return nil, err
	}
	var v struct {
		Mode         string `json:"mode"`
		NumExecutors int    `json:"numExecutors"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&v)
	info := &Info{Version: resp.Header.Get("X-Jenkins"), Mode: v.Mode, Executors: v.NumExecutors}
	if pl, err := c.Plugins(ctx); err == nil {
		info.Plugins = len(pl)
		for _, p := range pl {
			if p.Name == "workflow-job" || p.Name == "workflow-aggregator" {
				info.Pipeline = true
			}
		}
	}
	return info, nil
}

// Plugin is an installed Jenkins plugin.
type Plugin struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Version   string `json:"version"`
	Active    bool   `json:"active"`
	Enabled   bool   `json:"enabled"`
	HasUpdate bool   `json:"has_update"`
	URL       string `json:"url"`
}

// Plugins lists installed plugins.
func (c *Client) Plugins(ctx context.Context) ([]Plugin, error) {
	resp, err := c.do(ctx, http.MethodGet, "/pluginManager/api/json?depth=1&tree=plugins[shortName,longName,version,active,enabled,hasUpdate,url]", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := expect(resp, 200); err != nil {
		return nil, err
	}
	var v struct {
		Plugins []struct {
			ShortName string `json:"shortName"`
			LongName  string `json:"longName"`
			Version   string `json:"version"`
			Active    bool   `json:"active"`
			Enabled   bool   `json:"enabled"`
			HasUpdate bool   `json:"hasUpdate"`
			URL       string `json:"url"`
		} `json:"plugins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, err
	}
	out := make([]Plugin, 0, len(v.Plugins))
	for _, p := range v.Plugins {
		out = append(out, Plugin{p.ShortName, p.LongName, p.Version, p.Active, p.Enabled, p.HasUpdate, p.URL})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// InstallPlugins asks Jenkins to install plugins ("name" or "name@version") with dependencies.
func (c *Client) InstallPlugins(ctx context.Context, names []string) error {
	var b strings.Builder
	b.WriteString("<jenkins>")
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !strings.Contains(n, "@") {
			n += "@latest"
		}
		fmt.Fprintf(&b, `<install plugin="%s" />`, xmlEscape(n))
	}
	b.WriteString("</jenkins>")
	resp, err := c.do(ctx, http.MethodPost, "/pluginManager/installNecessaryPlugins", strings.NewReader(b.String()), "text/xml")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return expect(resp, 200, 302)
}

// UninstallPlugin removes a plugin (takes effect after restart).
func (c *Client) UninstallPlugin(ctx context.Context, name string) error {
	resp, err := c.do(ctx, http.MethodPost, "/pluginManager/plugin/"+url.PathEscape(name)+"/doUninstall", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return expect(resp, 200, 302)
}

// UpdateJobs reports pending plugin installation jobs.
func (c *Client) UpdateJobs(ctx context.Context) (pending int, restartNeeded bool, err error) {
	resp, err := c.do(ctx, http.MethodGet, "/updateCenter/api/json?depth=1&tree=restartRequiredForCompletion,jobs[status[success,type]]", nil, "")
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	if err := expect(resp, 200); err != nil {
		return 0, false, err
	}
	var v struct {
		Restart bool `json:"restartRequiredForCompletion"`
		Jobs    []struct {
			Status struct {
				Success *bool  `json:"success"`
				Type    string `json:"type"`
			} `json:"status"`
		} `json:"jobs"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&v)
	for _, j := range v.Jobs {
		if j.Status.Success == nil && j.Status.Type != "" && j.Status.Type != "Success" && j.Status.Type != "Failure" && j.Status.Type != "Skipped" {
			pending++
		}
	}
	return pending, v.Restart, nil
}

// SafeRestart restarts Jenkins once running builds finish.
func (c *Client) SafeRestart(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodPost, "/safeRestart", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return expect(resp, 200, 302, 503)
}

// ---- running pipeline snippets ----

// RunRequest describes one bridge step.
type RunRequest struct {
	JobName   string            // unique, e.g. goose-123-2
	Workspace string            // agent path to the workspace
	Script    string            // pipeline snippet (or full `pipeline { }`)
	Env       map[string]string // exported via withEnv
	Timeout   time.Duration
}

// Run executes a snippet, streaming console output to w. Returns the Jenkins result
// (SUCCESS, UNSTABLE, FAILURE, ABORTED).
func (c *Client) Run(ctx context.Context, r RunRequest, w io.Writer) (string, error) {
	script := c.WrapScript(r)
	cfg := jobXML(script)
	if err := c.createJob(ctx, r.JobName, cfg); err != nil {
		return "", err
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c.deleteJob(dctx, r.JobName)
	}()
	qurl, err := c.build(ctx, r.JobName)
	if err != nil {
		return "", err
	}
	number, err := c.waitExecutable(ctx, qurl)
	if err != nil {
		return "", err
	}
	jobPath := "/job/" + url.PathEscape(r.JobName) + "/" + strconv.Itoa(number)
	if err := c.streamLog(ctx, jobPath, w); err != nil {
		if ctx.Err() != nil {
			c.stop(jobPath)
			return "ABORTED", ctx.Err()
		}
		return "", err
	}
	// The log can finish a moment before the result is recorded.
	for i := 0; i < 40; i++ {
		res, building, err := c.result(ctx, jobPath)
		if err != nil {
			return "", err
		}
		if !building && res != "" {
			return res, nil
		}
		select {
		case <-ctx.Done():
			c.stop(jobPath)
			return "ABORTED", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("jenkins: build result not available")
}

// WrapScript turns a snippet into a complete scripted pipeline bound to the workspace.
func (c *Client) WrapScript(r RunRequest) string {
	s := strings.TrimSpace(r.Script)
	if strings.HasPrefix(s, "pipeline") && strings.Contains(s, "{") {
		return s // full declarative pipeline: run as-is
	}
	var env []string
	keys := make([]string, 0, len(r.Env))
	for k := range r.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, groovyString(k+"="+r.Env[k]))
	}
	node := ""
	if c.cfg.Node != "" {
		node = groovyString(c.cfg.Node)
	}
	var b strings.Builder
	if r.Timeout > 0 {
		fmt.Fprintf(&b, "timeout(time: %d, unit: 'SECONDS') {\n", int(r.Timeout.Seconds()))
	}
	fmt.Fprintf(&b, "node(%s) {\n", node)
	if ws := c.MapPath(r.Workspace); ws != "" {
		fmt.Fprintf(&b, "ws(%s) {\n", groovyString(ws))
	}
	fmt.Fprintf(&b, "withEnv([%s]) {\n", strings.Join(env, ", "))
	b.WriteString(s)
	b.WriteString("\n}\n")
	if r.Workspace != "" {
		b.WriteString("}\n")
	}
	b.WriteString("}\n")
	if r.Timeout > 0 {
		b.WriteString("}\n")
	}
	return b.String()
}

// MapPath translates an agent path to the controller's filesystem.
func (c *Client) MapPath(p string) string {
	if p == "" || c.cfg.PathMap == "" {
		return p
	}
	for _, pair := range strings.Split(c.cfg.PathMap, ",") {
		from, to, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && strings.HasPrefix(p, from) {
			return to + strings.TrimPrefix(p, from)
		}
	}
	return p
}

func jobXML(script string) string {
	return `<?xml version='1.1' encoding='UTF-8'?>
<flow-definition plugin="workflow-job">
  <description>Ephemeral job created by Plumber</description>
  <keepDependencies>false</keepDependencies>
  <properties/>
  <definition class="org.jenkinsci.plugins.workflow.cps.CpsFlowDefinition" plugin="workflow-cps">
    <script>` + xmlEscape(script) + `</script>
    <sandbox>true</sandbox>
  </definition>
  <disabled>false</disabled>
</flow-definition>`
}

func (c *Client) createJob(ctx context.Context, name, cfg string) error {
	resp, err := c.do(ctx, http.MethodPost, "/createItem?name="+url.QueryEscape(name), strings.NewReader(cfg), "application/xml")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusBadRequest { // exists: update
		resp2, err := c.do(ctx, http.MethodPost, "/job/"+url.PathEscape(name)+"/config.xml", strings.NewReader(cfg), "application/xml")
		if err != nil {
			return err
		}
		defer resp2.Body.Close()
		return expect(resp2, 200)
	}
	if err := expect(resp, 200); err != nil {
		if resp.StatusCode == 500 || resp.StatusCode == 404 {
			return fmt.Errorf("%w (is the Pipeline plugin, workflow-aggregator, installed?)", err)
		}
		return err
	}
	return nil
}

func (c *Client) deleteJob(ctx context.Context, name string) {
	resp, err := c.do(ctx, http.MethodPost, "/job/"+url.PathEscape(name)+"/doDelete", nil, "")
	if err == nil {
		resp.Body.Close()
	}
}

func (c *Client) build(ctx context.Context, name string) (string, error) {
	resp, err := c.do(ctx, http.MethodPost, "/job/"+url.PathEscape(name)+"/build?delay=0sec", nil, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := expect(resp, 201, 200); err != nil {
		return "", err
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", fmt.Errorf("jenkins: build queued without a queue location")
	}
	return strings.TrimRight(loc, "/") + "/api/json", nil
}

func (c *Client) waitExecutable(ctx context.Context, qurl string) (int, error) {
	for {
		resp, err := c.do(ctx, http.MethodGet, qurl, nil, "")
		if err != nil {
			return 0, err
		}
		var v struct {
			Cancelled  bool   `json:"cancelled"`
			Why        string `json:"why"`
			Executable *struct {
				Number int `json:"number"`
			} `json:"executable"`
		}
		err = json.NewDecoder(resp.Body).Decode(&v)
		resp.Body.Close()
		if err != nil {
			return 0, err
		}
		if v.Cancelled {
			return 0, fmt.Errorf("jenkins: queue item cancelled")
		}
		if v.Executable != nil {
			return v.Executable.Number, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
}

func (c *Client) streamLog(ctx context.Context, jobPath string, w io.Writer) error {
	start := 0
	for {
		resp, err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/logText/progressiveText?start=%d", jobPath, start), nil, "")
		if err != nil {
			return err
		}
		if resp.StatusCode == 404 { // build not started writing yet
			resp.Body.Close()
		} else {
			_, err = io.Copy(w, resp.Body)
			resp.Body.Close()
			if err != nil {
				return err
			}
			if n, err := strconv.Atoi(resp.Header.Get("X-Text-Size")); err == nil {
				start = n
			}
			if resp.Header.Get("X-More-Data") != "true" {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (c *Client) result(ctx context.Context, jobPath string) (string, bool, error) {
	resp, err := c.do(ctx, http.MethodGet, jobPath+"/api/json?tree=result,building", nil, "")
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	var v struct {
		Result   string `json:"result"`
		Building bool   `json:"building"`
	}
	err = json.NewDecoder(resp.Body).Decode(&v)
	return v.Result, v.Building, err
}

func (c *Client) stop(jobPath string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if resp, err := c.do(ctx, http.MethodPost, jobPath+"/stop", nil, ""); err == nil {
		resp.Body.Close()
	}
}

// ---- Groovy helpers ----

// StepCall renders `name(key: value, ...)` from step inputs, for `uses: jenkins/<step>`.
func StepCall(name string, args map[string]any) string {
	if v, ok := args["_"]; ok && len(args) == 1 {
		return name + "(" + GroovyValue(v) + ")"
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+GroovyValue(args[k]))
	}
	return name + "(" + strings.Join(parts, ", ") + ")"
}

// GroovyValue converts YAML values to Groovy literals.
func GroovyValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		// $class / raw groovy: `!groovy expr`
		if strings.HasPrefix(x, "!groovy ") {
			return strings.TrimPrefix(x, "!groovy ")
		}
		return groovyString(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = GroovyValue(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		if len(x) == 0 {
			return "[:]"
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			key := k
			if strings.ContainsAny(k, "$ -.") {
				key = groovyString(k)
			}
			parts[i] = key + ": " + GroovyValue(x[k])
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return groovyString(fmt.Sprint(v))
}

func groovyString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", "")
	return "'" + r.Replace(s) + "'"
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 300 {
		out = out[:300] + "…"
	}
	return out
}
