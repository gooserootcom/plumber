package engine

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"goosecicd/internal/store"
)

// fakeTools puts stub terraform / ansible-playbook / trivy / sonar-scanner binaries on PATH.
// Each records its arguments in $GOOSE_WORKSPACE/calls.log.
func fakeTools(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	stubs := map[string]string{
		"terraform": `echo "terraform $*" >> "$GOOSE_WORKSPACE/calls.log"
case "$1" in
  plan) exit 2 ;;
  show) echo "Plan: 1 to add" ;;
  output) echo '{"url":{"value":"https://app.example.com","sensitive":false},"pw":{"value":"x","sensitive":true}}' ;;
esac`,
		"ansible-playbook": `echo "ansible-playbook $*" >> "$GOOSE_WORKSPACE/calls.log"
for a in "$@"; do case "$a" in @*) cat "${a#@}" >> "$GOOSE_WORKSPACE/calls.log"; echo >> "$GOOSE_WORKSPACE/calls.log";; esac; done`,
		"trivy":         `echo "trivy $*" >> "$GOOSE_WORKSPACE/calls.log"; case "$*" in *--exit-code\ 1*CRITICAL*) exit 1;; esac`,
		"sonar-scanner": `echo "sonar-scanner $* token=$SONAR_TOKEN" >> "$GOOSE_WORKSPACE/calls.log"`,
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestInfraAndQualityPlugins(t *testing.T) {
	fakeTools(t)
	e, ctx := newTestEngine(t)
	cfg := `
jobs:
  infra:
    steps:
      - mkdir -p tf deploy
      - uses: terraform
        with: { command: plan, dir: tf, workspace: staging, vars: { region: eu-west-1 } }
      - uses: terraform
        with: { command: apply, dir: tf }
      - touch deploy/site.yml
      - uses: ansible
        with:
          playbook: deploy/site.yml
          inventory: "10.0.0.1,10.0.0.2"
          user: deploy
          become: true
          extra_vars: { version: "1.2.3" }
      - uses: sonarqube
        with: { host_url: "https://sonar.example.com", token: "${{ params.sonar }}", project_key: acme }
      - uses: trivy
        with: { severity: HIGH }
      - uses: trivy
        continue_on_error: true
        with: { severity: CRITICAL }
      - cat calls.log
  check:
    needs: infra
    steps:
      - test "${{ needs.infra.outputs.has_changes }}" = true
      - test "${{ needs.infra.outputs.url }}" = "https://app.example.com"
      - test -z "${{ needs.infra.outputs.pw }}"
`
	cfg = "params:\n  - { name: sonar, type: secret }\n" + cfg
	p := &store.Pipeline{Name: "tools", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t", Params: map[string]string{"sonar": "sq-token-123"}})
	if err != nil {
		t.Fatal(err)
	}
	r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed)
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	var log string
	for _, j := range jobs {
		b, _ := e.Logs.Read(j.ID, 0)
		if j.Key == "infra" {
			log = string(b)
		}
		if r.Status != store.StatusSuccess {
			t.Logf("%s %s %s\n%s", j.Key, j.Status, j.Error, b)
		}
	}
	if r.Status != store.StatusSuccess {
		t.Fatalf("run %s: %s", r.Status, r.Error)
	}
	for _, want := range []string{
		"terraform init -input=false",
		"terraform workspace select -or-create staging",
		"terraform plan -input=false -out=tfplan -detailed-exitcode",
		"terraform apply -input=false -auto-approve",
		"ansible-playbook -i 10.0.0.1,10.0.0.2, ",
		"-u deploy --become -e @",
		`{"version":"1.2.3"}`,
		"sonar-scanner -Dsonar.projectKey=acme",
		"-Dsonar.qualitygate.wait=true",
		"token=****",
		"trivy fs --exit-code 1 --severity HIGH --no-progress --scanners vuln,secret,misconfig .",
		"Step failed but continue_on_error",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log missing %q", want)
		}
	}
	if strings.Contains(log, "sq-token-123") {
		t.Error("sonar token leaked")
	}
	arts, _ := e.Store.RunArtifacts(ctx, run.ID)
	if len(arts) != 1 || !strings.HasSuffix(arts[0].Path, "tfplan.txt") {
		t.Errorf("artifacts = %+v, want tf/tfplan.txt", arts)
	}
}

// startSSHServer runs a minimal SSH server that executes "exec" requests with sh.
func startSSHServer(t *testing.T, clientKey ssh.PublicKey) (addr, fingerprint string) {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hostPriv)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if string(k.Marshal()) == string(clientKey.Marshal()) {
			return nil, nil
		}
		return nil, os.ErrPermission
	}}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range creqs {
							if req.Type != "exec" {
								req.Reply(false, nil)
								continue
							}
							n := binary.BigEndian.Uint32(req.Payload[:4])
							cmd := exec.Command("sh", "-c", string(req.Payload[4:4+n]))
							cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
							req.Reply(true, nil)
							code := 0
							if err := cmd.Run(); err != nil {
								code = 1
								if ee, ok := err.(*exec.ExitError); ok {
									code = ee.ExitCode()
								}
							}
							st := make([]byte, 4)
							binary.BigEndian.PutUint32(st, uint32(code))
							ch.SendRequest("exit-status", false, st)
							return
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String(), ssh.FingerprintSHA256(hostSigner.PublicKey())
}

func TestSSHDeploy(t *testing.T) {
	_, clientPriv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(clientPriv)
	addr, fp := startSSHServer(t, signer.PublicKey())
	remote := t.TempDir()

	e, ctx := newTestEngine(t)
	cfg := `
params:
  - { name: key, type: secret }
  - { name: addr }
  - { name: fp }
  - { name: remote }
jobs:
  deploy:
    steps:
      - mkdir -p dist/sub && echo v1 > dist/index.html && echo deep > dist/sub/a.txt
      - uses: ssh
        with:
          host: ${{ params.addr }}
          user: deploy
          key: ${{ params.key }}
          fingerprint: ${{ params.fp }}
          upload: dist:${{ params.remote }}/release
          env: { GREETING: "it's live" }
          script: |
            cd "${{ params.remote }}"
            test "$(cat release/index.html)" = v1
            test "$(cat release/sub/a.txt)" = deep
            echo "$GREETING" > done.txt
      - uses: ssh
        continue_on_error: true
        with:
          host: ${{ params.addr }}
          user: deploy
          key: ${{ params.key }}
          fingerprint: "SHA256:wrong"
          script: touch "${{ params.remote }}/should-not-exist"
`
	p := &store.Pipeline{Name: "ssh", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t", Params: map[string]string{
		"key": string(pem.EncodeToMemory(block)), "addr": addr, "fp": fp, "remote": remote}})
	if err != nil {
		t.Fatal(err)
	}
	r := waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed)
	jobs, _ := e.Store.RunJobs(ctx, run.ID)
	b, _ := e.Logs.Read(jobs[0].ID, 0)
	if r.Status != store.StatusSuccess {
		t.Fatalf("run %s: %s\n%s", r.Status, jobs[0].Error, b)
	}
	got, _ := os.ReadFile(filepath.Join(remote, "done.txt"))
	if strings.TrimSpace(string(got)) != "it's live" {
		t.Errorf("done.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(remote, "should-not-exist")); err == nil {
		t.Error("ssh ran despite a host key mismatch")
	}
	if !strings.Contains(string(b), "host key mismatch") {
		t.Errorf("expected host key mismatch in log:\n%s", b)
	}
}

// The production gate from examples/release-pipeline.yml must not open after a failed build,
// must run when staging was skipped on purpose, and must not run after a failed staging deploy.
func TestReleaseGate(t *testing.T) {
	e, ctx := newTestEngine(t)
	cfg := `
params:
  - { name: skip_staging, type: bool, default: "false" }
  - { name: image_ok, default: "true" }
  - { name: staging_ok, default: "true" }
jobs:
  image: { steps: ['test "${{ params.image_ok }}" = true'] }
  staging:
    needs: image
    if: params.skip_staging != 'true'
    steps: ['test "${{ params.staging_ok }}" = true']
  production:
    needs: [image, staging]
    if: always() && needs.image.status == 'success' && (needs.staging.status == 'success' || params.skip_staging == 'true')
    steps: [echo deployed]
`
	p := &store.Pipeline{Name: "gate", Branch: "main", ConfigSource: "inline", Config: cfg}
	if err := e.Store.CreatePipeline(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		params map[string]string
		want   string
	}{
		{map[string]string{}, store.StatusSuccess},
		{map[string]string{"image_ok": "false"}, store.StatusSkipped},
		{map[string]string{"image_ok": "false", "skip_staging": "true"}, store.StatusSkipped},
		{map[string]string{"skip_staging": "true"}, store.StatusSuccess},
		{map[string]string{"staging_ok": "false"}, store.StatusSkipped},
	} {
		run, err := e.Trigger(ctx, TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "t", Params: c.params})
		if err != nil {
			t.Fatal(err)
		}
		waitRun(t, e, run.ID, store.StatusSuccess, store.StatusFailed)
		jobs, _ := e.Store.RunJobs(ctx, run.ID)
		for _, j := range jobs {
			if j.Key == "production" && j.Status != c.want {
				t.Errorf("params %v: production = %s, want %s", c.params, j.Status, c.want)
			}
		}
	}
}
