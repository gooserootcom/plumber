package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"goosecicd/internal/auth"
	"goosecicd/internal/engine"
	"goosecicd/internal/logs"
	"goosecicd/internal/secrets"
	"goosecicd/internal/store"
)

type mcpEnv struct {
	t      *testing.T
	srv    *httptest.Server
	tokens map[string]string // role -> token
}

func newMCPEnv(t *testing.T) *mcpEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "goose.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	lg, _ := logs.New(filepath.Join(dir, "logs"))
	box, _ := secrets.New(make([]byte, 32))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := engine.New(st, lg, box, dir, filepath.Join(dir, "work"), quiet)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.Start(ctx)
	if err := e.StartBuiltinAgent(ctx, "test-agent", 2, nil, "test"); err != nil {
		t.Fatal(err)
	}
	s := &Server{E: e, S: st, Log: quiet, Version: "test"}
	env := &mcpEnv{t: t, srv: httptest.NewServer(s.Handler()), tokens: map[string]string{}}
	t.Cleanup(env.srv.Close)
	for _, role := range []string{store.RoleViewer, store.RoleMaintainer} {
		u := &store.User{Username: role + "-user", DisplayName: role, Role: role}
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		tok := auth.NewToken("gct_")
		if _, err := st.CreateAPIToken(ctx, u.ID, "mcp", auth.HashToken(tok)); err != nil {
			t.Fatal(err)
		}
		env.tokens[role] = tok
	}
	return env
}

func (e *mcpEnv) post(token, body string) (*http.Response, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func (e *mcpEnv) rpc(role, method string, params any) map[string]any {
	e.t.Helper()
	p, _ := json.Marshal(params)
	res, b := e.post(e.tokens[role], `{"jsonrpc":"2.0","id":7,"method":"`+method+`","params":`+string(p)+`}`)
	if res.StatusCode != 200 {
		e.t.Fatalf("%s: HTTP %d %s", method, res.StatusCode, b)
	}
	var out struct {
		ID     int            `json:"id"`
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		e.t.Fatalf("%s: %v: %s", method, err, b)
	}
	if out.Error != nil {
		e.t.Fatalf("%s: rpc error %d %s", method, out.Error.Code, out.Error.Message)
	}
	if out.ID != 7 {
		e.t.Fatalf("%s: id %d", method, out.ID)
	}
	return out.Result
}

// tool calls a tool and returns its text output and whether it reported an error.
func (e *mcpEnv) tool(role, name string, args map[string]any) (string, bool) {
	e.t.Helper()
	res := e.rpc(role, "tools/call", map[string]any{"name": name, "arguments": args})
	content := res["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	return text, isErr
}

func (e *mcpEnv) toolJSON(role, name string, args map[string]any, out any) {
	e.t.Helper()
	text, isErr := e.tool(role, name, args)
	if isErr {
		e.t.Fatalf("%s failed: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		e.t.Fatalf("%s: %v: %s", name, err, text)
	}
}

func TestMCPProtocol(t *testing.T) {
	env := newMCPEnv(t)

	res, _ := env.post("", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if res.StatusCode != 401 || !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("no token: HTTP %d", res.StatusCode)
	}
	if res, _ := env.post("nope", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); res.StatusCode != 401 {
		t.Fatalf("bad token: HTTP %d", res.StatusCode)
	}

	init := env.rpc(store.RoleViewer, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	if init["protocolVersion"] != "2025-06-18" {
		t.Fatalf("protocolVersion %v", init["protocolVersion"])
	}
	if init["serverInfo"].(map[string]any)["name"] != "plumber" {
		t.Fatalf("serverInfo %v", init["serverInfo"])
	}
	if v := env.rpc(store.RoleViewer, "initialize", map[string]any{"protocolVersion": "1999-01-01"})["protocolVersion"]; v != mcpVersions[0] {
		t.Fatalf("unknown version should fall back to latest, got %v", v)
	}

	if res, b := env.post(env.tokens[store.RoleViewer], `{"jsonrpc":"2.0","method":"notifications/initialized"}`); res.StatusCode != 202 || len(b) != 0 {
		t.Fatalf("notification: HTTP %d %s", res.StatusCode, b)
	}

	res, b := env.post(env.tokens[store.RoleViewer], `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"nope"}]`)
	var batch []rpcResponse
	if err := json.Unmarshal(b, &batch); err != nil || res.StatusCode != 200 || len(batch) != 2 || batch[1].Error == nil || batch[1].Error.Code != rpcMethodNotFound {
		t.Fatalf("batch: HTTP %d %s", res.StatusCode, b)
	}

	if req, _ := http.NewRequest("GET", env.srv.URL+"/mcp", nil); true {
		res, _ := http.DefaultClient.Do(req)
		if res.StatusCode != 405 {
			t.Fatalf("GET /mcp: HTTP %d", res.StatusCode)
		}
	}

	names := func(role string) map[string]bool {
		out := map[string]bool{}
		for _, tl := range env.rpc(role, "tools/list", map[string]any{})["tools"].([]any) {
			m := tl.(map[string]any)
			if m["inputSchema"].(map[string]any)["type"] != "object" {
				t.Fatalf("tool %v: schema type", m["name"])
			}
			out[m["name"].(string)] = true
		}
		return out
	}
	viewer, maint := names(store.RoleViewer), names(store.RoleMaintainer)
	if !viewer["list_runs"] || viewer["run_pipeline"] || viewer["create_pipeline"] {
		t.Fatalf("viewer tools: %v", viewer)
	}
	if len(maint) != len(mcpTools) {
		t.Fatalf("maintainer sees %d of %d tools", len(maint), len(mcpTools))
	}

	if text, isErr := env.tool(store.RoleViewer, "run_pipeline", map[string]any{"pipeline": "x"}); !isErr || !strings.Contains(text, "developer") {
		t.Fatalf("viewer run_pipeline: %v %s", isErr, text)
	}

	resources := env.rpc(store.RoleViewer, "resources/list", map[string]any{})["resources"].([]any)
	if len(resources) == 0 {
		t.Fatal("no doc resources")
	}
	doc := env.rpc(store.RoleViewer, "resources/read", map[string]any{"uri": "plumber://docs/pipeline-file"})
	if !strings.Contains(doc["contents"].([]any)[0].(map[string]any)["text"].(string), "jobs") {
		t.Fatal("pipeline-file doc has no content")
	}
	if text, _ := env.tool(store.RoleViewer, "read_docs", nil); !strings.Contains(text, "pipeline-file") {
		t.Fatalf("read_docs index: %s", text)
	}
}

func TestMCPPipelineWorkflow(t *testing.T) {
	env := newMCPEnv(t)
	const m = store.RoleMaintainer
	cfg := "params:\n  - { name: who, default: world }\njobs:\n  build:\n    steps:\n      - echo \"hello ${{ params.who }}\"\n  test:\n    needs: build\n    steps:\n      - echo checking\n      - echo boom assertion failed && exit 3\n"

	var valid struct {
		Valid bool `json:"valid"`
	}
	env.toolJSON(store.RoleViewer, "validate_pipeline", map[string]any{"config": cfg}, &valid)
	if !valid.Valid {
		t.Fatal("config should be valid")
	}
	if text, _ := env.tool(store.RoleViewer, "validate_pipeline", map[string]any{"config": "jobs: {a: {needs: b, steps: [x]}}"}); !strings.Contains(text, `"valid":false`) {
		t.Fatalf("invalid config: %s", text)
	}

	var created struct {
		Pipeline store.Pipeline `json:"pipeline"`
	}
	env.toolJSON(m, "create_pipeline", map[string]any{"name": "demo", "config": cfg, "description": "made by AI"}, &created)
	if created.Pipeline.ID == 0 || created.Pipeline.WebhookSecret != "" {
		t.Fatalf("created %+v", created.Pipeline)
	}

	var pl map[string]any
	env.toolJSON(store.RoleViewer, "get_pipeline", map[string]any{"pipeline": "demo"}, &pl)
	if pl["params"] == nil || len(pl["jobs"].([]any)) != 2 {
		t.Fatalf("get_pipeline: %v", pl)
	}

	var run runSummary
	env.toolJSON(m, "run_pipeline", map[string]any{"pipeline": "demo", "params": map[string]any{"who": "mcp"}}, &run)
	if run.ID == 0 || run.Params["who"] != "mcp" || run.Pipeline != "demo" {
		t.Fatalf("run %+v", run)
	}

	var waited struct {
		State string       `json:"state"`
		Run   runSummary   `json:"run"`
		Jobs  []jobSummary `json:"jobs"`
	}
	env.toolJSON(store.RoleViewer, "wait_for_run", map[string]any{"run_id": run.ID, "timeout_seconds": 120}, &waited)
	if waited.State != "finished" || waited.Run.Status != store.StatusFailed {
		t.Fatalf("wait_for_run: %+v", waited)
	}

	var diag struct {
		FailedJobs []struct {
			Job     jobSummary `json:"job"`
			LogTail string     `json:"log_tail"`
		} `json:"failed_jobs"`
	}
	env.toolJSON(store.RoleViewer, "diagnose_run", map[string]any{"run_id": run.ID}, &diag)
	if len(diag.FailedJobs) != 1 || diag.FailedJobs[0].Job.Key != "test" || !strings.Contains(diag.FailedJobs[0].LogTail, "boom assertion") ||
		!strings.Contains(diag.FailedJobs[0].Job.FailedStep, "exit 3") {
		t.Fatalf("diagnose_run: %+v", diag)
	}

	var waitedJobs = map[string]int64{}
	for _, j := range waited.Jobs {
		waitedJobs[j.Key] = j.ID
	}
	text, isErr := env.tool(store.RoleViewer, "get_job_log", map[string]any{"job_id": waitedJobs["build"], "grep": "HELLO"})
	if isErr || !strings.Contains(text, "hello mcp") {
		t.Fatalf("get_job_log grep: %s", text)
	}

	if text, isErr := env.tool(store.RoleViewer, "get_run", map[string]any{"run_id": 999999}); !isErr || !strings.Contains(text, "no run with id 999999") {
		t.Fatalf("missing run: %v %s", isErr, text)
	}

	var runs []runSummary
	env.toolJSON(store.RoleViewer, "list_runs", map[string]any{"pipeline": "demo", "status": "failed"}, &runs)
	if len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("list_runs: %+v", runs)
	}

	// Fix the pipeline through update_pipeline and confirm the next run passes.
	fixed := strings.Replace(cfg, ` && exit 3`, ``, 1)
	env.toolJSON(m, "update_pipeline", map[string]any{"pipeline": created.Pipeline.ID, "config": fixed}, &map[string]any{})
	var after struct {
		Pipeline store.Pipeline `json:"pipeline"`
	}
	env.toolJSON(store.RoleViewer, "get_pipeline", map[string]any{"pipeline": "demo"}, &after)
	if after.Pipeline.Description != "made by AI" || after.Pipeline.Config != fixed {
		t.Fatalf("update_pipeline should only change config: %+v", after.Pipeline)
	}
	var replay runSummary
	env.toolJSON(m, "rerun", map[string]any{"run_id": run.ID}, &replay)
	if replay.Trigger != "rerun" || replay.Params["who"] != "mcp" {
		t.Fatalf("rerun: %+v", replay)
	}
	env.toolJSON(m, "run_pipeline", map[string]any{"pipeline": "demo"}, &run)
	env.toolJSON(store.RoleViewer, "wait_for_run", map[string]any{"run_id": run.ID, "timeout_seconds": 120}, &waited)
	if waited.Run.Status != store.StatusSuccess {
		t.Fatalf("rerun after fix: %+v", waited)
	}

	if text, isErr := env.tool(m, "delete_pipeline", map[string]any{"pipeline": "demo", "confirm_name": "dem"}); !isErr {
		t.Fatalf("delete without the right confirm_name: %s", text)
	}
	if text, isErr := env.tool(m, "delete_pipeline", map[string]any{"pipeline": "demo", "confirm_name": "demo"}); isErr {
		t.Fatalf("delete: %s", text)
	}
	if text, isErr := env.tool(store.RoleViewer, "get_pipeline", map[string]any{"pipeline": "demo"}); !isErr {
		t.Fatalf("pipeline should be gone: %s", text)
	}
}

func TestLogExcerpt(t *testing.T) {
	log := []byte("\x1b[32mone\x1b[0m\r\ntwo\nthree ERROR\nfour\n")
	if out, total := logExcerpt(log, 2, ""); out != "three ERROR\nfour" || total != 4 {
		t.Fatalf("tail: %q %d", out, total)
	}
	if out, _ := logExcerpt(log, 10, "error"); out != "3: three ERROR" {
		t.Fatalf("grep: %q", out)
	}
	if out, _ := logExcerpt(log, 10, ""); bytes.Contains([]byte(out), []byte("\x1b")) {
		t.Fatalf("ansi left in %q", out)
	}
}
