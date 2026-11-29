package api

// Model Context Protocol (MCP) server, so AI assistants and agents can drive Plumber.
//
// Transport: Streamable HTTP in its stateless form. Every JSON-RPC message is a
// POST to /mcp and the reply comes back as plain JSON. No sessions and no
// server-initiated stream. Clients that only speak stdio use `goose mcp`, which
// relays stdin/stdout to this endpoint.
//
// Auth: an API token (Authorization: Bearer ...). Tools act as the token's owner.
// Each tool calls the matching REST route in-process, so role checks, validation,
// audit entries and secret masking are the same as for the REST API. tools/list
// only shows the tools the caller's role may use.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	docguide "goosecicd/docs/guide"
	"goosecicd/internal/store"
)

// Protocol revisions this server understands, newest first.
var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const mcpInstructions = `Plumber is a CI/CD server. Pipelines are defined in goose.yml; a run executes a pipeline's jobs and steps on agents.
Typical flows:
- Investigate a failure: list_runs (status "failed") → diagnose_run → get_job_log for more context.
- Ship something: get_pipeline (to see its params) → run_pipeline → wait_for_run → approve_job if it stops at an approval gate.
- Write or change a pipeline: read_docs("pipeline-file") → validate_pipeline → create_pipeline / update_pipeline.
Pipelines can be referred to by id or by name. Tools act with the permissions of the API token's owner.`

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

// mcpBearer insists on an API token: MCP clients are programs, never the browser UI.
func mcpBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="plumber"`)
			httpError(w, http.StatusUnauthorized, "an API token is required (Authorization: Bearer <token>)")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func mcpMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	// Stateless server: no GET event stream and no sessions to DELETE.
	w.Header().Set("Allow", http.MethodPost)
	httpError(w, http.StatusMethodNotAllowed, "this MCP endpoint only accepts POST")
}

func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{rpcParseError, err.Error()}})
		return
	}
	body = bytes.TrimSpace(body)
	var msgs []json.RawMessage
	batch := len(body) > 0 && body[0] == '['
	if batch {
		err = json.Unmarshal(body, &msgs)
	} else {
		msgs = []json.RawMessage{body}
	}
	if err != nil || len(msgs) == 0 {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{rpcParseError, "invalid JSON-RPC message"}})
		return
	}
	var out []rpcResponse
	for _, m := range msgs {
		if resp := s.mcpHandle(r, m); resp != nil {
			out = append(out, *resp)
		}
	}
	switch {
	case len(out) == 0: // only notifications or client responses
		w.WriteHeader(http.StatusAccepted)
	case batch:
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusOK, out[0])
	}
}

// mcpHandle processes one JSON-RPC message; nil means there is nothing to send back.
func (s *Server) mcpHandle(r *http.Request, raw json.RawMessage) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{rpcParseError, "invalid JSON: " + err.Error()}}
	}
	isNotification := len(req.ID) == 0
	if req.Method == "" {
		if isNotification {
			return &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{rpcInvalidRequest, "missing method"}}
		}
		return nil // a response to a server request; we never send any
	}
	result, rerr := s.mcpDispatch(r, req)
	if isNotification {
		return nil
	}
	resp := &rpcResponse{JSONRPC: "2.0", ID: req.ID}
	if rerr != nil {
		resp.Error = rerr
	} else {
		resp.Result = result
	}
	return resp
}

func (s *Server) mcpDispatch(r *http.Request, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := mcpVersions[0]
		for _, v := range mcpVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"listChanged": false, "subscribe": false},
			},
			"serverInfo":   map[string]any{"name": "plumber", "title": "Plumber by Gooseroot", "version": s.Version},
			"instructions": mcpInstructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools := []map[string]any{}
		for _, t := range mcpTools {
			if store.RoleRank(user(r).Role) >= store.RoleRank(t.Role) {
				tools = append(tools, t.describe())
			}
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{rpcInvalidParams, "invalid params: " + err.Error()}
		}
		t := findTool(p.Name)
		if t == nil {
			return nil, &rpcError{rpcInvalidParams, "unknown tool " + strconv.Quote(p.Name)}
		}
		return s.callTool(r, t, p.Arguments), nil
	case "resources/list":
		g, err := loadGuide()
		if err != nil {
			return nil, &rpcError{-32603, err.Error()}
		}
		list := []map[string]any{}
		for _, pg := range g.Pages {
			list = append(list, map[string]any{"uri": "plumber://docs/" + pg.Slug, "name": pg.Slug, "title": pg.Title,
				"description": pg.Summary, "mimeType": "text/markdown"})
		}
		return map[string]any{"resources": list}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(req.Params, &p)
		pg, err := guidePage(strings.TrimPrefix(p.URI, "plumber://docs/"))
		if err != nil || !strings.HasPrefix(p.URI, "plumber://docs/") {
			return nil, &rpcError{-32002, "resource not found: " + p.URI}
		}
		return map[string]any{"contents": []map[string]any{{"uri": p.URI, "mimeType": "text/markdown", "text": "# " + pg.Title + "\n\n" + pg.Body}}}, nil
	}
	if strings.HasPrefix(req.Method, "notifications/") {
		return nil, nil
	}
	return nil, &rpcError{rpcMethodNotFound, "method not found: " + req.Method}
}

func (s *Server) callTool(r *http.Request, t *mcpTool, args map[string]any) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	errResult := func(msg string) map[string]any {
		return map[string]any{"content": []map[string]any{{"type": "text", "text": msg}}, "isError": true}
	}
	if store.RoleRank(user(r).Role) < store.RoleRank(t.Role) {
		return errResult(fmt.Sprintf("%s requires the %s role; this token's user is a %s", t.Name, t.Role, user(r).Role))
	}
	c := &mcpCall{s: s, r: r, args: args}
	out, err := t.Run(c)
	if err != nil {
		return errResult(err.Error())
	}
	text, ok := out.(string)
	if !ok {
		b, err := json.Marshal(out)
		if err != nil {
			return errResult(err.Error())
		}
		text = string(b)
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
}

// ---- tool plumbing ----

type mcpTool struct {
	Name        string
	Title       string
	Description string
	Role        string // minimum role
	ReadOnly    bool
	Destructive bool
	Props       map[string]any // JSON Schema properties
	Required    []string
	Run         func(c *mcpCall) (any, error)
}

func (t *mcpTool) describe() map[string]any {
	props := t.Props
	if props == nil {
		props = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(t.Required) > 0 {
		schema["required"] = t.Required
	}
	return map[string]any{
		"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": schema,
		"annotations": map[string]any{"title": t.Title, "readOnlyHint": t.ReadOnly, "destructiveHint": t.Destructive, "openWorldHint": false},
	}
}

func findTool(name string) *mcpTool {
	for i := range mcpTools {
		if mcpTools[i].Name == name {
			return &mcpTools[i]
		}
	}
	return nil
}

// mcpCall is one tool invocation.
type mcpCall struct {
	s    *Server
	r    *http.Request
	args map[string]any
}

func (c *mcpCall) ctx() context.Context { return c.r.Context() }

func (c *mcpCall) has(key string) bool { _, ok := c.args[key]; return ok }

func (c *mcpCall) str(key string) string {
	switch v := c.args[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func (c *mcpCall) int(key string, def int64) int64 {
	switch v := c.args[key].(type) {
	case float64:
		return int64(v)
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(v, "#")), 10, 64); err == nil {
			return n
		}
	}
	return def
}

func (c *mcpCall) bool(key string) bool {
	switch v := c.args[key].(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(v)
		return b
	}
	return false
}

// id reads a required numeric id argument.
func (c *mcpCall) id(key string) (int64, error) {
	if n := c.int(key, 0); n > 0 {
		return n, nil
	}
	return 0, fmt.Errorf("%s is required (a positive number)", key)
}

// pipeline resolves a pipeline given by id or by name.
func (c *mcpCall) pipeline(key string) (*store.Pipeline, error) {
	ref := strings.TrimSpace(c.str(key))
	if ref == "" {
		return nil, fmt.Errorf("%s is required (a pipeline id or name)", key)
	}
	if n, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if p, err := c.s.S.GetPipeline(c.ctx(), n); err == nil {
			return p, nil
		}
	}
	pls, err := c.s.S.ListPipelines(c.ctx())
	if err != nil {
		return nil, err
	}
	var names []string
	for _, p := range pls {
		if strings.EqualFold(p.Name, ref) {
			return p, nil
		}
		names = append(names, p.Name)
	}
	return nil, fmt.Errorf("no pipeline %q; pipelines are: %s", ref, strings.Join(names, ", "))
}

// api calls a REST route in-process as the same user and decodes the JSON reply into out (if not nil).
func (c *mcpCall) api(method, path string, body, out any) error {
	b, err := c.raw(method, path, body)
	if err != nil || out == nil || len(b) == 0 {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c *mcpCall) raw(method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	// Drop chi's routing state of the outer /mcp request, or chi would route this
	// request as a continuation of it (same method, same matched path).
	ctx := context.WithValue(c.ctx(), chi.RouteCtxKey, (*chi.Context)(nil))
	req, err := http.NewRequestWithContext(ctx, method, path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.r.Header.Get("Authorization"))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = c.r.RemoteAddr
	rec := httptest.NewRecorder()
	c.s.router.ServeHTTP(rec, req)
	if rec.Code >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		if rec.Code == http.StatusNotFound {
			return nil, fmt.Errorf("%s: %s", e.Error, describePath(req.URL.Path))
		}
		return nil, errors.New(e.Error)
	}
	return rec.Body.Bytes(), nil
}

// reload re-reads a just-created run so joined fields (the pipeline name) are filled in.
func (c *mcpCall) reload(r *store.Run) *store.Run {
	if fresh, err := c.s.S.GetRun(c.ctx(), r.ID); err == nil {
		return fresh
	}
	return r
}

// ---- output shaping (keep replies small: AI context is precious) ----

type runSummary struct {
	ID            int64             `json:"id"`
	Pipeline      string            `json:"pipeline"`
	PipelineID    int64             `json:"pipeline_id"`
	Number        int64             `json:"number"`
	Status        string            `json:"status"`
	Trigger       string            `json:"trigger"`
	Actor         string            `json:"actor,omitempty"`
	Branch        string            `json:"branch,omitempty"`
	Tag           string            `json:"tag,omitempty"`
	Commit        string            `json:"commit,omitempty"`
	CommitMessage string            `json:"commit_message,omitempty"`
	Params        map[string]string `json:"params,omitempty"`
	Error         string            `json:"error,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	Duration      string            `json:"duration,omitempty"`
	URL           string            `json:"url"`
}

func (c *mcpCall) summarize(r *store.Run) runSummary {
	out := runSummary{ID: r.ID, Pipeline: r.PipelineName, PipelineID: r.PipelineID, Number: r.Number, Status: r.Status, Trigger: r.Trigger,
		Actor: r.Actor, Branch: r.Branch, Tag: r.Tag, Commit: r.CommitSHA, CommitMessage: firstLine(r.CommitMessage), Params: r.Params,
		Error: r.Error, CreatedAt: r.CreatedAt, URL: fmt.Sprintf("%s/runs/%d", c.s.E.ServerURL(), r.ID)}
	if r.StartedAt.Valid {
		end := time.Now()
		if r.FinishedAt.Valid {
			end = r.FinishedAt.Time
		}
		out.Duration = end.Sub(r.StartedAt.Time).Round(time.Second).String()
	}
	return out
}

type jobSummary struct {
	ID         int64             `json:"id"`
	Key        string            `json:"key"`
	Name       string            `json:"name,omitempty"`
	Stage      string            `json:"stage,omitempty"`
	Status     string            `json:"status"`
	Needs      []string          `json:"needs,omitempty"`
	Agent      string            `json:"agent,omitempty"`
	Attempt    int               `json:"attempt,omitempty"`
	Error      string            `json:"error,omitempty"`
	FailedStep string            `json:"failed_step,omitempty"`
	Approval   string            `json:"approval_message,omitempty"`
	CanApprove bool              `json:"can_approve,omitempty"`
	ApprovedBy string            `json:"approved_by,omitempty"`
	Pending    string            `json:"pending_reason,omitempty"`
	Outputs    map[string]string `json:"outputs,omitempty"`
	Steps      []string          `json:"steps,omitempty"`
}

func summarizeJob(j *store.Job, withSteps bool) jobSummary {
	out := jobSummary{ID: j.ID, Key: j.Key, Status: j.Status, Needs: j.Needs, Agent: j.AgentName, Error: j.Error,
		Approval: j.ApprovalMessage, ApprovedBy: j.ApprovedBy, Outputs: j.Outputs}
	if j.Name != j.JobID {
		out.Name = j.Name
	}
	out.Stage = j.Stage
	if j.Attempt > 1 {
		out.Attempt = j.Attempt
	}
	for _, st := range j.Steps {
		if st.Status == store.StatusFailed && out.FailedStep == "" {
			out.FailedStep = fmt.Sprintf("%s (exit %d)", st.Name, st.ExitCode)
		}
		if withSteps {
			out.Steps = append(out.Steps, st.Name+": "+st.Status)
		}
	}
	return out
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)

// logExcerpt cleans a job log and keeps the last n lines (or the lines matching grep).
func logExcerpt(b []byte, n int, grep string) (string, int) {
	text := ansiEscape.ReplaceAllString(string(b), "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	total := len(lines)
	if grep != "" {
		g := strings.ToLower(grep)
		var hits []string
		for i, l := range lines {
			if strings.Contains(strings.ToLower(l), g) {
				hits = append(hits, fmt.Sprintf("%d: %s", i+1, l))
			}
		}
		lines = hits
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > 256<<10 {
		out = "…" + out[len(out)-256<<10:]
	}
	return out, total
}

// describePath turns an API path into words for error messages: /api/runs/9 → "no run with id 9".
func describePath(path string) string {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/"), "/"), "/")
	kinds := map[string]string{"runs": "run", "jobs": "job", "pipelines": "pipeline", "secrets": "secret", "artifacts": "artifact"}
	if len(parts) >= 2 {
		if k, ok := kinds[parts[0]]; ok {
			return fmt.Sprintf("no %s with id %s", k, parts[1])
		}
	}
	return path
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func clamp(n, lo, hi int64) int64 {
	return max(lo, min(n, hi))
}

// ---- docs ----

func loadGuide() (*docguide.Guide, error) {
	guideOnce.Do(func() { guide, guideErr = docguide.Load() })
	return guide, guideErr
}

func guidePage(slug string) (*docguide.Page, error) {
	g, err := loadGuide()
	if err != nil {
		return nil, err
	}
	for i := range g.Pages {
		if g.Pages[i].Slug == slug {
			return &g.Pages[i], nil
		}
	}
	return nil, store.ErrNotFound
}

// ---- tools ----

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

var (
	pPipeline = prop("string", "Pipeline id or name.")
	pRunID    = prop("integer", "Run id (the id field, not the per-pipeline run number).")
	pJobID    = prop("integer", "Job id, from get_run or diagnose_run.")
)

var pipelineFields = map[string]any{
	"name":          prop("string", "Pipeline name: no spaces, slashes, '?' or '#'."),
	"description":   prop("string", "Short description."),
	"folder":        prop("string", "Folder to group the pipeline under, e.g. team/backend."),
	"repo_url":      prop("string", "Git repository URL to check out."),
	"branch":        prop("string", "Default branch (default main)."),
	"config_source": map[string]any{"type": "string", "enum": []string{"inline", "repo"}, "description": "inline: goose.yml is stored in Plumber (config). repo: read config_path from the repository."},
	"config_path":   prop("string", "Path of the pipeline file in the repository when config_source is repo (default .plumber/plumber.yml; .yaml is also accepted)."),
	"config":        prop("string", "The goose.yml content when config_source is inline. Check it with validate_pipeline first."),
	"credential":    prop("string", "Name of the secret used to authenticate git clones."),
	"paused":        prop("boolean", "Paused pipelines ignore automatic triggers."),
}

func withPipeline(extra map[string]any) map[string]any {
	m := map[string]any{"pipeline": prop("string", "Id or current name of the pipeline to change.")}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

var mcpTools []mcpTool

func init() {
	mcpTools = []mcpTool{
		// ---- read (viewer) ----
		{
			Name: "whoami", Title: "Who am I", Role: store.RoleViewer, ReadOnly: true,
			Description: "The user this token acts as (and their role), plus the server version and URL.",
			Run: func(c *mcpCall) (any, error) {
				u := user(c.r)
				return map[string]any{"username": u.Username, "display_name": u.DisplayName, "role": u.Role,
					"server_url": c.s.E.ServerURL(), "server_version": c.s.Version}, nil
			},
		},
		{
			Name: "get_dashboard", Title: "Dashboard", Role: store.RoleViewer, ReadOnly: true,
			Description: "Overview of the CI system: run stats for the last 24h and 7 days, active runs, pipelines whose last run failed, jobs waiting for approval, queue depth and agent capacity.",
			Run: func(c *mcpCall) (any, error) {
				var d map[string]any
				if err := c.api("GET", "/api/dashboard", nil, &d); err != nil {
					return nil, err
				}
				delete(d, "per_day")
				delete(d, "recent")
				for _, key := range []string{"active", "failing"} {
					var runs []*store.Run
					if b, err := json.Marshal(d[key]); err == nil && json.Unmarshal(b, &runs) == nil {
						sums := []runSummary{}
						for _, r := range runs {
							sums = append(sums, c.summarize(r))
						}
						d[key] = sums
					}
				}
				var approvals []struct {
					store.Job
					Run *store.Run `json:"run"`
				}
				if b, err := json.Marshal(d["approvals"]); err == nil && json.Unmarshal(b, &approvals) == nil {
					list := []map[string]any{}
					for _, a := range approvals {
						item := map[string]any{"job": summarizeJob(&a.Job, false)}
						if a.Run != nil {
							item["run"] = c.summarize(a.Run)
						}
						list = append(list, item)
					}
					d["approvals"] = list
				}
				return d, nil
			},
		},
		{
			Name: "list_pipelines", Title: "List pipelines", Role: store.RoleViewer, ReadOnly: true,
			Description: "All pipelines with their triggers, health (success rate over 30 days, -1 if unknown) and last run.",
			Props: map[string]any{
				"query":  prop("string", "Only pipelines whose name, folder or description contains this text."),
				"folder": prop("string", "Only pipelines in this folder (or below it)."),
			},
			Run: func(c *mcpCall) (any, error) {
				var list []pipelineView
				if err := c.api("GET", "/api/pipelines", nil, &list); err != nil {
					return nil, err
				}
				q, folder := strings.ToLower(c.str("query")), strings.Trim(c.str("folder"), "/ ")
				out := []map[string]any{}
				for _, p := range list {
					if q != "" && !strings.Contains(strings.ToLower(p.Name+" "+p.Folder+" "+p.Description), q) {
						continue
					}
					if folder != "" && p.Folder != folder && !strings.HasPrefix(p.Folder, folder+"/") {
						continue
					}
					item := map[string]any{"id": p.ID, "name": p.Name, "folder": p.Folder, "description": p.Description, "repo_url": p.RepoURL,
						"branch": p.Branch, "config_source": p.ConfigSource, "paused": p.Paused, "triggers": p.Triggers, "health": p.Health}
					if p.LastRun != nil {
						item["last_run"] = map[string]any{"id": p.LastRun.ID, "number": p.LastRun.Number, "status": p.LastRun.Status,
							"branch": p.LastRun.Branch, "created_at": p.LastRun.CreatedAt}
					}
					out = append(out, item)
				}
				return out, nil
			},
		},
		{
			Name: "get_pipeline", Title: "Get pipeline", Role: store.RoleViewer, ReadOnly: true,
			Description: "One pipeline: settings, inline goose.yml (config), triggers, schedules, run parameters, the job graph and the last run.",
			Props:       map[string]any{"pipeline": pPipeline}, Required: []string{"pipeline"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				var d map[string]any
				if err := c.api("GET", fmt.Sprintf("/api/pipelines/%d", p.ID), nil, &d); err != nil {
					return nil, err
				}
				if pl, ok := d["pipeline"].(map[string]any); ok {
					delete(pl, "webhook_secret")
				}
				if lr, ok := d["last_run"].(map[string]any); ok {
					delete(lr, "config")
				}
				var spec struct {
					Spec *struct {
						Params any `json:"params"`
					} `json:"spec"`
					Error string `json:"error"`
					Graph any    `json:"graph"`
				}
				if err := c.api("GET", fmt.Sprintf("/api/pipelines/%d/spec", p.ID), nil, &spec); err == nil {
					d["jobs"] = spec.Graph
					if spec.Spec != nil {
						d["params"] = spec.Spec.Params
					}
					if spec.Error != "" {
						d["spec_error"] = spec.Error
					}
				}
				return d, nil
			},
		},
		{
			Name: "list_runs", Title: "List runs", Role: store.RoleViewer, ReadOnly: true,
			Description: "Recent runs, newest first, optionally filtered by pipeline, status and branch.",
			Props: map[string]any{
				"pipeline": prop("string", "Pipeline id or name (default: all pipelines)."),
				"status":   prop("string", "Comma separated statuses: queued, running, waiting, success, failed, cancelled."),
				"branch":   prop("string", "Only runs of this branch."),
				"limit":    prop("integer", "How many runs (default 20, at most 100)."),
				"before":   prop("integer", "Only runs with an id lower than this (for paging back)."),
			},
			Run: func(c *mcpCall) (any, error) {
				f := store.RunFilter{Limit: int(clamp(c.int("limit", 20), 1, 100)), BeforeID: c.int("before", 0), Branch: c.str("branch")}
				if c.str("pipeline") != "" {
					p, err := c.pipeline("pipeline")
					if err != nil {
						return nil, err
					}
					f.PipelineID = p.ID
				}
				for _, st := range strings.Split(c.str("status"), ",") {
					if st = strings.TrimSpace(st); st != "" {
						f.Status = append(f.Status, st)
					}
				}
				runs, err := c.s.S.ListRuns(c.ctx(), f)
				if err != nil {
					return nil, err
				}
				out := []runSummary{}
				for _, r := range runs {
					out = append(out, c.summarize(r))
				}
				return out, nil
			},
		},
		{
			Name: "get_run", Title: "Get run", Role: store.RoleViewer, ReadOnly: true,
			Description: "A run with each job's status, error, failed step, outputs and steps, plus artifacts and test counts.",
			Props:       map[string]any{"run_id": pRunID}, Required: []string{"run_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("run_id")
				if err != nil {
					return nil, err
				}
				return c.runDetail(id, true)
			},
		},
		{
			Name: "diagnose_run", Title: "Diagnose run", Role: store.RoleViewer, ReadOnly: true,
			Description: "Everything needed to explain why a run failed, in one call: the failed jobs with their failed step, error and the tail of their logs, plus failed tests.",
			Props: map[string]any{"run_id": pRunID,
				"log_lines": prop("integer", "Log lines to include per failed job (default 80, at most 400).")},
			Required: []string{"run_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("run_id")
				if err != nil {
					return nil, err
				}
				run, err := c.runDetail(id, false)
				if err != nil {
					return nil, err
				}
				n := int(clamp(c.int("log_lines", 80), 1, 400))
				var failed []map[string]any
				for _, j := range run["jobs"].([]jobSummary) {
					if j.Status != store.StatusFailed {
						continue
					}
					b, err := c.raw("GET", fmt.Sprintf("/api/jobs/%d/log", j.ID), nil)
					if err != nil {
						return nil, err
					}
					tail, total := logExcerpt(b, n, "")
					failed = append(failed, map[string]any{"job": j, "log_tail": tail, "log_lines_total": total})
				}
				var tests []store.TestCase
				_ = c.api("GET", fmt.Sprintf("/api/runs/%d/tests", id), nil, &tests)
				var failedTests []store.TestCase
				for _, t := range tests {
					if t.Status == "failed" && len(failedTests) < 50 {
						t.Message = truncate(t.Message, 2000)
						failedTests = append(failedTests, t)
					}
				}
				out := map[string]any{"run": run["run"], "failed_jobs": nonNil(failed), "failed_tests": nonNil(failedTests)}
				if len(failed) == 0 {
					out["note"] = "no job failed in this run"
				}
				return out, nil
			},
		},
		{
			Name: "get_job_log", Title: "Get job log", Role: store.RoleViewer, ReadOnly: true,
			Description: "A job's log with colour codes removed: the last lines, or only the lines containing some text (with line numbers).",
			Props: map[string]any{"job_id": pJobID,
				"tail_lines": prop("integer", "How many lines from the end (default 200, at most 2000)."),
				"grep":       prop("string", "Only lines containing this text (case-insensitive).")},
			Required: []string{"job_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("job_id")
				if err != nil {
					return nil, err
				}
				b, err := c.raw("GET", fmt.Sprintf("/api/jobs/%d/log", id), nil)
				if err != nil {
					return nil, err
				}
				n := int(clamp(c.int("tail_lines", 200), 1, 2000))
				text, total := logExcerpt(b, n, c.str("grep"))
				if total == 0 {
					return "(the log is empty)", nil
				}
				return fmt.Sprintf("[job %d log: %d lines in total]\n%s", id, total, text), nil
			},
		},
		{
			Name: "get_run_tests", Title: "Get test results", Role: store.RoleViewer, ReadOnly: true,
			Description: "Test results reported by a run (failed first).",
			Props: map[string]any{"run_id": pRunID,
				"status": map[string]any{"type": "string", "enum": []string{"failed", "passed", "skipped", "all"}, "description": "Which results (default failed)."},
				"limit":  prop("integer", "At most this many (default 100, at most 1000).")},
			Required: []string{"run_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("run_id")
				if err != nil {
					return nil, err
				}
				var tests []store.TestCase
				if err := c.api("GET", fmt.Sprintf("/api/runs/%d/tests", id), nil, &tests); err != nil {
					return nil, err
				}
				want, limit := c.str("status"), int(clamp(c.int("limit", 100), 1, 1000))
				if want == "" {
					want = "failed"
				}
				counts := map[string]int{}
				out := []store.TestCase{}
				for _, t := range tests {
					counts[t.Status]++
					if (want == "all" || t.Status == want) && len(out) < limit {
						t.Message = truncate(t.Message, 2000)
						out = append(out, t)
					}
				}
				return map[string]any{"counts": counts, "tests": out}, nil
			},
		},
		{
			Name: "get_test_health", Title: "Test health", Role: store.RoleViewer, ReadOnly: true,
			Description: "Flaky tests (passed and failed on the same commit, or flipping) and quarantined tests of a pipeline.",
			Props:       map[string]any{"pipeline": pPipeline}, Required: []string{"pipeline"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				var out any
				return out, c.api("GET", fmt.Sprintf("/api/pipelines/%d/test-health", p.ID), nil, &out)
			},
		},
		{
			Name: "wait_for_run", Title: "Wait for run", Role: store.RoleViewer, ReadOnly: true,
			Description: "Block until a run finishes or stops at an approval gate, or until the timeout passes, then return its status and jobs. If state is still_running, call it again to keep waiting.",
			Props: map[string]any{"run_id": pRunID,
				"timeout_seconds": prop("integer", "How long to wait (default 25, at most 300). Keep it below your tool-call timeout.")},
			Required: []string{"run_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("run_id")
				if err != nil {
					return nil, err
				}
				deadline := time.Now().Add(time.Duration(clamp(c.int("timeout_seconds", 25), 1, 300)) * time.Second)
				for {
					d, err := c.runDetail(id, false)
					if err != nil {
						return nil, err
					}
					run := d["run"].(runSummary)
					waiting := false
					for _, j := range d["jobs"].([]jobSummary) {
						waiting = waiting || j.Status == store.StatusWaiting
					}
					switch {
					case store.Terminal(run.Status):
						d["state"] = "finished"
					case waiting:
						d["state"] = "waiting_for_approval"
					case time.Now().After(deadline):
						d["state"] = "still_running"
					}
					if d["state"] != nil {
						return d, nil
					}
					select {
					case <-c.ctx().Done():
						return nil, c.ctx().Err()
					case <-time.After(2 * time.Second):
					}
				}
			},
		},
		{
			Name: "validate_pipeline", Title: "Validate goose.yml", Role: store.RoleViewer, ReadOnly: true,
			Description: "Check a goose.yml: syntax, job graph and expressions. Returns problems, or the job graph, triggers and params when valid.",
			Props:       map[string]any{"config": prop("string", "The goose.yml content.")}, Required: []string{"config"},
			Run: func(c *mcpCall) (any, error) {
				var out any
				return out, c.api("POST", "/api/validate", map[string]string{"config": c.str("config")}, &out)
			},
		},
		{
			Name: "import_jenkinsfile", Title: "Convert Jenkinsfile", Role: store.RoleViewer, ReadOnly: true,
			Description: "Convert a declarative Jenkinsfile into goose.yml. Returns the YAML and warnings about anything that could not be converted.",
			Props:       map[string]any{"jenkinsfile": prop("string", "The Jenkinsfile content.")}, Required: []string{"jenkinsfile"},
			Run: func(c *mcpCall) (any, error) {
				var out any
				return out, c.api("POST", "/api/import/jenkinsfile", map[string]string{"jenkinsfile": c.str("jenkinsfile")}, &out)
			},
		},
		{
			Name: "list_agents", Title: "List agents", Role: store.RoleViewer, ReadOnly: true,
			Description: "Build agents with their labels, capacity, running jobs and whether they are online.",
			Run: func(c *mcpCall) (any, error) {
				var out any
				return out, c.api("GET", "/api/agents", nil, &out)
			},
		},
		{
			Name: "list_plugins", Title: "List plugins", Role: store.RoleViewer, ReadOnly: true,
			Description: "Step plugins that pipelines can use with `uses:`, with their inputs.",
			Run: func(c *mcpCall) (any, error) {
				var out any
				return out, c.api("GET", "/api/plugins", nil, &out)
			},
		},
		{
			Name: "read_docs", Title: "Read the Plumber guide", Role: store.RoleViewer, ReadOnly: true,
			Description: "The Plumber user guide. Without a page, lists the pages. With a page slug, returns that page in Markdown. Start with pipeline-file before writing goose.yml.",
			Props:       map[string]any{"page": prop("string", "Page slug, e.g. pipeline-file, triggers, jobs-and-steps, matrix, approvals, secrets.")},
			Run: func(c *mcpCall) (any, error) {
				slug := strings.TrimSpace(strings.TrimPrefix(c.str("page"), "/docs/"))
				if slug == "" {
					g, err := loadGuide()
					if err != nil {
						return nil, err
					}
					var b strings.Builder
					for _, p := range g.Pages {
						fmt.Fprintf(&b, "- %s (%s): %s\n", p.Slug, p.Section, p.Summary)
					}
					return b.String(), nil
				}
				p, err := guidePage(slug)
				if err != nil {
					return nil, fmt.Errorf("no guide page %q; call read_docs without a page to list them", slug)
				}
				return "# " + p.Title + "\n\n" + p.Body, nil
			},
		},

		// ---- operate (developer) ----
		{
			Name: "run_pipeline", Title: "Run pipeline", Role: store.RoleDeveloper,
			Description: "Start a run. Use get_pipeline first to see the pipeline's params. Returns the new run; follow it with wait_for_run.",
			Props: map[string]any{"pipeline": pPipeline,
				"branch": prop("string", "Branch to build (default: the pipeline's branch)."),
				"tag":    prop("string", "Tag to build instead of a branch."),
				"commit": prop("string", "Exact commit SHA to build."),
				"params": map[string]any{"type": "object", "description": "Run parameters by name, as strings (booleans as \"true\"/\"false\").", "additionalProperties": map[string]any{"type": "string"}}},
			Required: []string{"pipeline"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				params := map[string]string{}
				if m, ok := c.args["params"].(map[string]any); ok {
					values := &mcpCall{args: m}
					for k := range m {
						params[k] = values.str(k)
					}
				}
				var run store.Run
				body := map[string]any{"branch": c.str("branch"), "tag": c.str("tag"), "commit": c.str("commit"), "params": params}
				if err := c.api("POST", fmt.Sprintf("/api/pipelines/%d/run", p.ID), body, &run); err != nil {
					return nil, err
				}
				return c.summarize(c.reload(&run)), nil
			},
		},
		{
			Name: "cancel_run", Title: "Cancel run", Role: store.RoleDeveloper, Destructive: true,
			Description: "Cancel a queued or running run.",
			Props:       map[string]any{"run_id": pRunID}, Required: []string{"run_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("run_id")
				if err != nil {
					return nil, err
				}
				if err := c.api("POST", fmt.Sprintf("/api/runs/%d/cancel", id), nil, nil); err != nil {
					return nil, err
				}
				return fmt.Sprintf("run %d cancelled", id), nil
			},
		},
		{
			Name: "rerun", Title: "Re-run", Role: store.RoleDeveloper,
			Description: "Start a new run with the same goose.yml, revision and params as an earlier one. Edits made to the pipeline since then are not picked up: use run_pipeline for that.",
			Props:       map[string]any{"run_id": pRunID}, Required: []string{"run_id"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("run_id")
				if err != nil {
					return nil, err
				}
				var run store.Run
				if err := c.api("POST", fmt.Sprintf("/api/runs/%d/rerun", id), nil, &run); err != nil {
					return nil, err
				}
				return c.summarize(c.reload(&run)), nil
			},
		},
		{
			Name: "approve_job", Title: "Approve or reject a gate", Role: store.RoleDeveloper,
			Description: "Decide on a job waiting at an approval gate (status waiting). Only approve when the user has asked you to.",
			Props: map[string]any{"job_id": pJobID,
				"approve": prop("boolean", "true to approve, false to reject."),
				"comment": prop("string", "Reason, recorded in the audit log.")},
			Required: []string{"job_id", "approve"},
			Run: func(c *mcpCall) (any, error) {
				id, err := c.id("job_id")
				if err != nil {
					return nil, err
				}
				if !c.has("approve") {
					return nil, errors.New("approve is required (true or false)")
				}
				approve := c.bool("approve")
				if err := c.api("POST", fmt.Sprintf("/api/jobs/%d/approve", id), map[string]any{"approve": approve, "comment": c.str("comment")}, nil); err != nil {
					return nil, err
				}
				return fmt.Sprintf("job %d %s", id, map[bool]string{true: "approved", false: "rejected"}[approve]), nil
			},
		},

		// ---- configure (maintainer) ----
		{
			Name: "create_pipeline", Title: "Create pipeline", Role: store.RoleMaintainer,
			Description: "Create a pipeline. For an inline pipeline pass its goose.yml as config (validate it first). For a repo pipeline pass repo_url and config_source repo.",
			Props:       pipelineFields, Required: []string{"name"},
			Run: func(c *mcpCall) (any, error) {
				in := map[string]any{}
				for k := range pipelineFields {
					if c.has(k) {
						in[k] = c.args[k]
					}
				}
				var p store.Pipeline
				if err := c.api("POST", "/api/pipelines", in, &p); err != nil {
					return nil, err
				}
				p.WebhookSecret = ""
				return map[string]any{"pipeline": p, "url": fmt.Sprintf("%s/pipelines/%d", c.s.E.ServerURL(), p.ID)}, nil
			},
		},
		{
			Name: "update_pipeline", Title: "Update pipeline", Role: store.RoleMaintainer,
			Description: "Change a pipeline. Only the fields you pass change; pass config to replace its goose.yml (validate it first).",
			Props:       withPipeline(pipelineFields), Required: []string{"pipeline"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				in := map[string]any{"name": p.Name, "description": p.Description, "folder": p.Folder, "repo_url": p.RepoURL, "branch": p.Branch,
					"config_source": p.ConfigSource, "config_path": p.ConfigPath, "config": p.Config, "credential": p.Credential, "paused": p.Paused}
				for k := range pipelineFields {
					if c.has(k) {
						in[k] = c.args[k]
					}
				}
				var out struct {
					Pipeline  store.Pipeline `json:"pipeline"`
					SpecError string         `json:"spec_error"`
				}
				if err := c.api("PUT", fmt.Sprintf("/api/pipelines/%d", p.ID), in, &out); err != nil {
					return nil, err
				}
				out.Pipeline.WebhookSecret = ""
				res := map[string]any{"pipeline": out.Pipeline}
				if out.SpecError != "" {
					res["spec_error"] = out.SpecError
				}
				return res, nil
			},
		},
		{
			Name: "delete_pipeline", Title: "Delete pipeline", Role: store.RoleMaintainer, Destructive: true,
			Description: "Delete a pipeline with all its runs, logs and artifacts. This cannot be undone; only do it when the user explicitly asked.",
			Props: map[string]any{"pipeline": pPipeline,
				"confirm_name": prop("string", "The pipeline's exact name, to confirm.")},
			Required: []string{"pipeline", "confirm_name"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				if c.str("confirm_name") != p.Name {
					return nil, fmt.Errorf("confirm_name must be exactly %q", p.Name)
				}
				if err := c.api("DELETE", fmt.Sprintf("/api/pipelines/%d", p.ID), nil, nil); err != nil {
					return nil, err
				}
				return fmt.Sprintf("pipeline %s deleted", p.Name), nil
			},
		},
		{
			Name: "list_secrets", Title: "List secrets", Role: store.RoleMaintainer, ReadOnly: true,
			Description: "Secret names, scopes and providers. Values are never returned.",
			Props:       map[string]any{"pipeline": prop("string", "Only secrets scoped to this pipeline (id or name). Default: all.")},
			Run: func(c *mcpCall) (any, error) {
				path := "/api/secrets"
				if c.str("pipeline") != "" {
					p, err := c.pipeline("pipeline")
					if err != nil {
						return nil, err
					}
					path += "?pipeline_id=" + strconv.FormatInt(p.ID, 10)
				}
				var out any
				return out, c.api("GET", path, nil, &out)
			},
		},
		{
			Name: "set_secret", Title: "Set secret", Role: store.RoleMaintainer,
			Description: "Create or replace a secret that pipelines read as ${{ secrets.NAME }}. Global unless a pipeline is given.",
			Props: map[string]any{
				"name":        prop("string", "Name like an environment variable: letters, digits, underscore."),
				"value":       prop("string", "The secret value."),
				"pipeline":    prop("string", "Scope it to this pipeline (id or name)."),
				"description": prop("string", "What the secret is for."),
			},
			Required: []string{"name", "value"},
			Run: func(c *mcpCall) (any, error) {
				body := map[string]any{"name": c.str("name"), "value": c.str("value"), "description": c.str("description")}
				if c.str("pipeline") != "" {
					p, err := c.pipeline("pipeline")
					if err != nil {
						return nil, err
					}
					body["pipeline_id"] = p.ID
				}
				var sec store.Secret
				if err := c.api("POST", "/api/secrets", body, &sec); err != nil {
					return nil, err
				}
				return map[string]any{"name": sec.Name, "pipeline_id": sec.PipelineID, "updated_at": sec.UpdatedAt}, nil
			},
		},
		{
			Name: "list_variables", Title: "List variables", Role: store.RoleMaintainer, ReadOnly: true,
			Description: "Plain (non-secret) variables that pipelines read as ${{ vars.NAME }}, with names, scopes and values.",
			Props:       map[string]any{"pipeline": prop("string", "Only variables scoped to this pipeline (id or name). Default: all.")},
			Run: func(c *mcpCall) (any, error) {
				path := "/api/variables"
				if c.str("pipeline") != "" {
					p, err := c.pipeline("pipeline")
					if err != nil {
						return nil, err
					}
					path += "?pipeline_id=" + strconv.FormatInt(p.ID, 10)
				}
				var out any
				return out, c.api("GET", path, nil, &out)
			},
		},
		{
			Name: "set_variable", Title: "Set variable", Role: store.RoleMaintainer,
			Description: "Create or replace a plain variable that pipelines read as ${{ vars.NAME }}. Global unless a pipeline is given; pipeline variables override global ones. Not masked in logs: use set_secret for sensitive values.",
			Props: map[string]any{
				"name":        prop("string", "Name like an environment variable: letters, digits, underscore."),
				"value":       prop("string", "The variable value."),
				"pipeline":    prop("string", "Scope it to this pipeline (id or name)."),
				"description": prop("string", "What the variable is for."),
			},
			Required: []string{"name", "value"},
			Run: func(c *mcpCall) (any, error) {
				body := map[string]any{"name": c.str("name"), "value": c.str("value"), "description": c.str("description")}
				if c.str("pipeline") != "" {
					p, err := c.pipeline("pipeline")
					if err != nil {
						return nil, err
					}
					body["pipeline_id"] = p.ID
				}
				var v store.Variable
				if err := c.api("POST", "/api/variables", body, &v); err != nil {
					return nil, err
				}
				return v, nil
			},
		},
		{
			Name: "delete_variable", Title: "Delete variable", Role: store.RoleMaintainer, Destructive: true,
			Description: "Delete a variable by name. Global unless a pipeline is given.",
			Props: map[string]any{
				"name":     prop("string", "Variable name."),
				"pipeline": prop("string", "Delete the variable scoped to this pipeline (id or name) instead of the global one."),
			},
			Required: []string{"name"},
			Run: func(c *mcpCall) (any, error) {
				scope := int64(0)
				if c.str("pipeline") != "" {
					p, err := c.pipeline("pipeline")
					if err != nil {
						return nil, err
					}
					scope = p.ID
				}
				var list []store.Variable
				if err := c.api("GET", "/api/variables?pipeline_id="+strconv.FormatInt(scope, 10), nil, &list); err != nil {
					return nil, err
				}
				for _, v := range list {
					if v.Name == c.str("name") {
						if err := c.api("DELETE", fmt.Sprintf("/api/variables/%d", v.ID), nil, nil); err != nil {
							return nil, err
						}
						return "variable " + v.Name + " deleted", nil
					}
				}
				return nil, fmt.Errorf("variable %q not found in %s scope", c.str("name"), scopeLabel(scope))
			},
		},
		{
			Name: "quarantine_test", Title: "Quarantine test", Role: store.RoleMaintainer,
			Description: "Quarantine a flaky test: it keeps running, but its failures stop failing the job.",
			Props: map[string]any{"pipeline": pPipeline, "name": prop("string", "Test name."),
				"suite": prop("string", "Test suite (class or file), as shown in test results."), "reason": prop("string", "Why it is quarantined.")},
			Required: []string{"pipeline", "name"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				body := map[string]string{"suite": c.str("suite"), "name": c.str("name"), "reason": c.str("reason")}
				if err := c.api("POST", fmt.Sprintf("/api/pipelines/%d/quarantine", p.ID), body, nil); err != nil {
					return nil, err
				}
				return "quarantined " + store.TestKey(c.str("suite"), c.str("name")), nil
			},
		},
		{
			Name: "release_test", Title: "Release test from quarantine", Role: store.RoleMaintainer,
			Description: "Take a test out of quarantine so its failures fail the job again.",
			Props:       map[string]any{"pipeline": pPipeline, "name": prop("string", "Test name."), "suite": prop("string", "Test suite.")},
			Required:    []string{"pipeline", "name"},
			Run: func(c *mcpCall) (any, error) {
				p, err := c.pipeline("pipeline")
				if err != nil {
					return nil, err
				}
				q := url.Values{"suite": {c.str("suite")}, "name": {c.str("name")}}
				if err := c.api("DELETE", fmt.Sprintf("/api/pipelines/%d/quarantine?%s", p.ID, q.Encode()), nil, nil); err != nil {
					return nil, err
				}
				return "released " + store.TestKey(c.str("suite"), c.str("name")), nil
			},
		},
	}
}

// runDetail fetches a run through the API and shapes it for an AI reader.
func (c *mcpCall) runDetail(id int64, withSteps bool) (map[string]any, error) {
	var d struct {
		Run  *store.Run `json:"run"`
		Jobs []struct {
			store.Job
			Pending string `json:"pending_reason"`
			CanAppr bool   `json:"can_approve"`
		} `json:"jobs"`
		Artifacts []map[string]any `json:"artifacts"`
		Tests     map[string]int   `json:"tests"`
	}
	if err := c.api("GET", fmt.Sprintf("/api/runs/%d", id), nil, &d); err != nil {
		return nil, err
	}
	jobs := []jobSummary{}
	for i := range d.Jobs {
		j := summarizeJob(&d.Jobs[i].Job, withSteps)
		j.Pending, j.CanApprove = d.Jobs[i].Pending, d.Jobs[i].CanAppr
		jobs = append(jobs, j)
	}
	out := map[string]any{"run": c.summarize(d.Run), "jobs": jobs}
	if d.Tests["passed"]+d.Tests["failed"]+d.Tests["skipped"] > 0 {
		out["tests"] = d.Tests
	}
	if withSteps && len(d.Artifacts) > 0 {
		out["artifacts"] = d.Artifacts
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
