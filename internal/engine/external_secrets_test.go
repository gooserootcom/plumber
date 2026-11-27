package engine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goosecicd/internal/secrets"
	"goosecicd/internal/store"
)

// A Vault-backed secret is fetched at lease time, reaches the step and is
// masked in the log like a local one; local secrets keep working alongside.
func TestExternalSecretEndToEnd(t *testing.T) {
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "root" {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/v1/secret/data/app" {
			io.WriteString(w, `{"data":{"data":{"db_password":"vault-pw-123"},"metadata":{}}}`)
			return
		}
		w.WriteHeader(404)
	}))
	defer vault.Close()

	e, ctx := newTestEngine(t)
	e.Ext = secrets.NewExternal(&secrets.Vault{Addr: vault.URL, Token: "root", Client: vault.Client()})

	enc, _ := e.Box.Seal("local-value-456")
	if err := e.Store.PutSecret(ctx, &store.Secret{Name: "LOCAL", ValueEnc: enc}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutSecret(ctx, &store.Secret{Name: "DB_PASSWORD", Provider: "vault", Ref: "secret/app#db_password"}); err != nil {
		t.Fatal(err)
	}
	cfg := `
name: ext
jobs:
  use:
    steps:
      - test "${{ secrets.DB_PASSWORD }}" = vault-pw-123
      - echo "db=${{ secrets.DB_PASSWORD }} local=${{ secrets.LOCAL }}"
`
	p := &store.Pipeline{Name: "ext", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed)
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	b, _ := e.Logs.Read(jobs[0].ID, 0)
	if r.Status != store.StatusSuccess {
		t.Fatalf("run failed: %s\n%s", r.Error, b)
	}
	log := string(b)
	if strings.Contains(log, "vault-pw-123") || strings.Contains(log, "local-value-456") {
		t.Fatalf("secret leaked:\n%s", log)
	}
	if !strings.Contains(log, "db=**** local=****") {
		t.Fatalf("expected masked values:\n%s", log)
	}

	// Switching the secret back to a local value clears the reference.
	enc2, _ := e.Box.Seal("now-local")
	if err := e.Store.PutSecret(ctx, &store.Secret{Name: "DB_PASSWORD", ValueEnc: enc2}); err != nil {
		t.Fatal(err)
	}
	all, err := e.Secrets(ctx, p.ID)
	if err != nil || all["DB_PASSWORD"] != "now-local" {
		t.Fatalf("after switch: %v %v", all["DB_PASSWORD"], err)
	}

	// A broken reference fails loudly, but the other secrets still resolve.
	_ = e.Store.PutSecret(ctx, &store.Secret{Name: "BROKEN", Provider: "vault", Ref: "secret/missing#x"})
	all, err = e.Secrets(ctx, p.ID)
	if err == nil || !strings.Contains(err.Error(), "BROKEN") || all["LOCAL"] != "local-value-456" {
		t.Fatalf("broken ref: %v %v", all, err)
	}
}
