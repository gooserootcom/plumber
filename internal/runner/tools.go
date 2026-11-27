package runner

// Built-in plugins for deployment, code quality and infrastructure automation:
//
//	ssh        run commands / upload files on one or more servers (native Go SSH client)
//	terraform  init + validate/fmt/plan/apply/destroy/output
//	ansible    ansible-playbook with inline or file inventory, keys and extra vars
//	sonarqube  sonar-scanner with optional quality-gate wait
//	trivy      vulnerability / secret / misconfiguration scanning of files, images or IaC
//
// The CLI-backed plugins use the tool from the agent's PATH when the job runs on the
// shell executor and the binary is installed; otherwise they run in the tool's
// official container image (overridable with `with: { image: ... }`).

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"goosecicd/internal/pipeline"
)

// shQuote quotes s for POSIX sh.
func shQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,@+%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func shJoin(args ...string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = shQuote(a)
	}
	return strings.Join(q, " ")
}

func strMapOf(v any) map[string]string {
	out := map[string]string{}
	if m, ok := v.(map[string]any); ok {
		for k, x := range m {
			out[k] = fmt.Sprint(x)
		}
	}
	return out
}

// toolSpec describes how to run a CLI-backed plugin.
type toolSpec struct {
	plugin string // plugin name for messages
	bin    string // binary looked up on PATH
	image  string // default image when the binary is not available
	script string // POSIX sh script (arguments already quoted)
	env    map[string]string
	wd     string   // working directory (default: step workdir)
	mounts []string // extra host paths mounted at the same path in the tool container
}

// runTool executes a tool script on the host or in the tool's image.
func (j *job) runTool(ctx context.Context, i int, st pipeline.Step, with map[string]any, extra map[string]string, t toolSpec) error {
	env := map[string]string{}
	for k, v := range extra {
		env[k] = v
	}
	for k, v := range t.env {
		env[k] = v
	}
	wd := t.wd
	if wd == "" {
		wd = j.workdir(st)
	}
	for _, l := range strings.Split(strings.TrimSpace(t.script), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") && l != "set -e" {
			fmt.Fprintf(j.log, "\x1b[90m$ %s\x1b[0m\n", j.mask.Mask(l))
		}
	}
	image := str(with, "image", "")
	_, isShell := j.exec.(*shellExecutor)
	if image == "" && isShell {
		if _, err := exec.LookPath(t.bin); err == nil {
			code, err := j.runScript(ctx, i, t.script, j.stepEnv(i, env), wd)
			if err != nil {
				return err
			}
			if code != 0 {
				return fmt.Errorf("%s exited with code %d", t.plugin, code)
			}
			return nil
		}
	}
	if image == "" {
		image = t.image
	}
	if !dockerReady() {
		return fmt.Errorf("%s: %q is not installed on agent %s and Docker is not available to run %s", t.plugin, t.bin, j.r.Agent, image)
	}
	fmt.Fprintf(j.log, "\x1b[90m%s: running in %s\x1b[0m\n", t.plugin, image)
	mounts := append([]string{j.wp.ws, j.wp.tmp}, t.mounts...)
	ex := &dockerExecutor{jobID: j.a.JobID*1000 + int64(i), image: image, shell: "sh", mounts: mounts}
	if err := ex.Prepare(ctx, j.log); err != nil {
		ex.Cleanup(j.log)
		return err
	}
	defer ex.Cleanup(j.log)
	path := filepath.Join(j.wp.tmp, fmt.Sprintf("tool-%d.sh", i+1))
	if err := os.WriteFile(path, []byte(t.script+"\n"), 0o755); err != nil {
		return err
	}
	defer os.Remove(path)
	code, err := ex.Exec(ctx, path, wd, j.stepEnv(i, env), j.log)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s exited with code %d", t.plugin, code)
	}
	return nil
}

// writeSecretFile stores sensitive content in the job tmp dir (mode 0600).
func (j *job) writeSecretFile(i int, name, content string) (string, error) {
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	p := filepath.Join(j.wp.tmp, fmt.Sprintf("%s-%d", name, i+1))
	return p, os.WriteFile(p, []byte(content), 0o600)
}

// subdir resolves a workspace-relative directory input.
func (j *job) subdir(st pipeline.Step, d string) string {
	base := j.workdir(st)
	if d == "" || d == "." {
		return base
	}
	if filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(base, d)
}

// ---- terraform ----

func (j *job) pluginTerraform(ctx context.Context, i int, st pipeline.Step, with map[string]any, extra map[string]string) error {
	cmd := str(with, "command", "plan")
	dir := j.subdir(st, str(with, "dir", "."))
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("terraform: directory %s not found", str(with, "dir", "."))
	}
	env := map[string]string{"TF_IN_AUTOMATION": "1", "TF_INPUT": "0"}
	for k, v := range strMapOf(with["vars"]) {
		env["TF_VAR_"+k] = v
	}
	var varArgs []string
	for _, f := range list(with, "var_files") {
		varArgs = append(varArgs, "-var-file="+f)
	}
	var s strings.Builder
	s.WriteString("set -e\n")
	if cmd != "fmt" {
		init := []string{"terraform", "init", "-input=false"}
		for _, b := range list(with, "backend_config") {
			init = append(init, "-backend-config="+b)
		}
		if boolean(with, "upgrade") {
			init = append(init, "-upgrade")
		}
		s.WriteString(shJoin(init...) + "\n")
		if ws := str(with, "workspace", ""); ws != "" {
			s.WriteString(shJoin("terraform", "workspace", "select", "-or-create", ws) + "\n")
		}
	}
	args := list(with, "args")
	switch cmd {
	case "init":
	case "validate":
		s.WriteString(shJoin(append([]string{"terraform", "validate"}, args...)...) + "\n")
	case "fmt":
		s.WriteString(shJoin(append([]string{"terraform", "fmt", "-check", "-recursive", "-diff"}, args...)...) + "\n")
	case "plan":
		plan := append([]string{"terraform", "plan", "-input=false", "-out=tfplan", "-detailed-exitcode"}, varArgs...)
		if boolean(with, "destroy") {
			plan = append(plan, "-destroy")
		}
		s.WriteString("set +e\n" + shJoin(append(plan, args...)...) + "\nrc=$?\nset -e\n")
		s.WriteString(`if [ "$rc" = 1 ]; then exit 1; fi` + "\n")
		s.WriteString(`if [ "$rc" = 2 ]; then echo "has_changes=true" >> "$GOOSE_OUTPUT"; else echo "has_changes=false" >> "$GOOSE_OUTPUT"; fi` + "\n")
		s.WriteString("terraform show -no-color tfplan > tfplan.txt\n")
	case "apply", "destroy":
		a := append([]string{"terraform", cmd, "-input=false", "-auto-approve"}, varArgs...)
		s.WriteString(shJoin(append(a, args...)...) + "\n")
	case "output":
	default:
		return fmt.Errorf("terraform: unknown command %q (init, validate, fmt, plan, apply, destroy, output)", cmd)
	}
	if cmd == "apply" || cmd == "output" {
		s.WriteString("terraform output -json > terraform-outputs.json || true\n")
	}
	err := j.runTool(ctx, i, st, with, extra, toolSpec{plugin: "terraform", bin: "terraform",
		image: "hashicorp/terraform:1.9", script: s.String(), env: env, wd: dir})
	if err != nil {
		return err
	}
	rel, _ := filepath.Rel(j.wp.ws, dir)
	switch cmd {
	case "plan":
		j.uploadArtifacts(context.WithoutCancel(ctx), []string{filepath.Join(rel, "tfplan.txt")})
	case "apply", "output":
		// Expose terraform outputs as job outputs (needs.<job>.outputs.<name>).
		if b, err := os.ReadFile(filepath.Join(dir, "terraform-outputs.json")); err == nil {
			var outs map[string]struct {
				Value     any  `json:"value"`
				Sensitive bool `json:"sensitive"`
			}
			if json.Unmarshal(b, &outs) == nil {
				f, err := os.OpenFile(filepath.Join(j.wp.tmp, "outputs"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if err == nil {
					for k, o := range outs {
						if o.Sensitive {
							continue
						}
						v, ok := o.Value.(string)
						if !ok {
							vb, _ := json.Marshal(o.Value)
							v = string(vb)
						}
						if !strings.Contains(v, "\n") {
							fmt.Fprintf(f, "%s=%s\n", k, v)
						}
					}
					f.Close()
				}
			}
		}
	}
	return nil
}

// ---- ansible ----

func (j *job) pluginAnsible(ctx context.Context, i int, st pipeline.Step, with map[string]any, extra map[string]string) error {
	playbook := str(with, "playbook", "")
	if playbook == "" {
		return fmt.Errorf("ansible: 'playbook' is required")
	}
	env := map[string]string{"ANSIBLE_FORCE_COLOR": "1", "ANSIBLE_NOCOLOR": "0", "PY_COLORS": "1", "ANSIBLE_RETRY_FILES_ENABLED": "0"}
	if !boolean(with, "host_key_checking") {
		env["ANSIBLE_HOST_KEY_CHECKING"] = "False"
	}
	args := []string{"ansible-playbook"}
	if inv := str(with, "inventory", ""); inv != "" {
		switch {
		case strings.Contains(inv, "\n"):
			p := filepath.Join(j.wp.tmp, fmt.Sprintf("inventory-%d.ini", i+1))
			if err := os.WriteFile(p, []byte(inv+"\n"), 0o644); err != nil {
				return err
			}
			inv = p
		case !strings.Contains(inv, "/") && strings.Contains(inv, ",") && !strings.HasSuffix(inv, ","):
			inv += ","
		case !strings.Contains(inv, "/") && !strings.Contains(inv, ",") && !fileExists(filepath.Join(j.workdir(st), inv)):
			inv += "," // single host
		}
		args = append(args, "-i", inv)
	}
	if k := str(with, "private_key", ""); k != "" {
		p, err := j.writeSecretFile(i, "ansible-key", k)
		if err != nil {
			return err
		}
		args = append(args, "--private-key", p)
	}
	if v := str(with, "vault_password", ""); v != "" {
		p, err := j.writeSecretFile(i, "ansible-vault", v)
		if err != nil {
			return err
		}
		args = append(args, "--vault-password-file", p)
	}
	if u := str(with, "user", ""); u != "" {
		args = append(args, "-u", u)
	}
	if l := str(with, "limit", ""); l != "" {
		args = append(args, "--limit", l)
	}
	if t := str(with, "tags", ""); t != "" {
		args = append(args, "--tags", t)
	}
	if boolean(with, "check") {
		args = append(args, "--check", "--diff")
	}
	if boolean(with, "become") {
		args = append(args, "--become")
	}
	if ev, ok := with["extra_vars"]; ok && ev != nil {
		var b []byte
		switch v := ev.(type) {
		case string:
			b = []byte(v)
		default:
			b, _ = json.Marshal(v)
		}
		p := filepath.Join(j.wp.tmp, fmt.Sprintf("extra-vars-%d.json", i+1))
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return err
		}
		args = append(args, "-e", "@"+p)
	}
	args = append(args, list(with, "args")...)
	args = append(args, playbook)
	var s strings.Builder
	s.WriteString("set -e\n")
	if r := str(with, "requirements", ""); r != "" {
		s.WriteString(shJoin("ansible-galaxy", "install", "-r", r) + "\n")
	}
	s.WriteString(shJoin(args...) + "\n")
	return j.runTool(ctx, i, st, with, extra, toolSpec{plugin: "ansible", bin: "ansible-playbook",
		image: "alpine/ansible:latest", script: s.String(), env: env})
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func validEnvName(k string) bool {
	for i, r := range k {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return k != ""
}

// ---- sonarqube ----

func (j *job) pluginSonar(ctx context.Context, i int, st pipeline.Step, with map[string]any, extra map[string]string) error {
	host := str(with, "host_url", "")
	if host == "" {
		return fmt.Errorf("sonarqube: 'host_url' is required")
	}
	env := map[string]string{"SONAR_HOST_URL": host}
	if t := str(with, "token", ""); t != "" {
		env["SONAR_TOKEN"] = t
	}
	args := []string{"sonar-scanner"}
	if k := str(with, "project_key", ""); k != "" {
		args = append(args, "-Dsonar.projectKey="+k)
	} else if !fileExists(filepath.Join(j.workdir(st), "sonar-project.properties")) {
		return fmt.Errorf("sonarqube: set 'project_key' or add sonar-project.properties")
	}
	if v := str(with, "sources", ""); v != "" {
		args = append(args, "-Dsonar.sources="+v)
	}
	if v := str(with, "organization", ""); v != "" {
		args = append(args, "-Dsonar.organization="+v)
	}
	args = append(args, "-Dsonar.projectVersion="+str(with, "version", strconv.FormatInt(j.a.RunNumber, 10)))
	if !strings.EqualFold(str(with, "wait_quality_gate", "true"), "false") {
		args = append(args, "-Dsonar.qualitygate.wait=true", "-Dsonar.qualitygate.timeout="+str(with, "quality_gate_timeout", "300"))
	}
	args = append(args, list(with, "args")...)
	// Keep the scanner cache between runs on this agent.
	cache := filepath.Join(j.r.WorkDir, "cache", "sonar")
	_ = os.MkdirAll(cache, 0o777)
	env["SONAR_USER_HOME"] = cache
	return j.runTool(ctx, i, st, with, extra, toolSpec{plugin: "sonarqube", bin: "sonar-scanner",
		image: "sonarsource/sonar-scanner-cli:latest", script: shJoin(args...), env: env, mounts: []string{cache}})
}

// ---- trivy ----

func (j *job) pluginTrivy(ctx context.Context, i int, st pipeline.Step, with map[string]any, extra map[string]string) error {
	scan := str(with, "scan_type", "fs")
	switch scan {
	case "fs", "image", "config", "repo", "rootfs", "sbom":
	default:
		return fmt.Errorf("trivy: unknown scan_type %q (fs, image, config, repo, rootfs, sbom)", scan)
	}
	target := str(with, "target", ".")
	exitCode := "1"
	if strings.EqualFold(str(with, "fail_on_findings", "true"), "false") {
		exitCode = "0"
	}
	args := []string{"trivy", scan, "--exit-code", exitCode, "--severity", str(with, "severity", "HIGH,CRITICAL"), "--no-progress"}
	if scan == "fs" || scan == "repo" || scan == "rootfs" {
		args = append(args, "--scanners", str(with, "scanners", "vuln,secret,misconfig"))
	}
	if boolean(with, "ignore_unfixed") {
		args = append(args, "--ignore-unfixed")
	}
	if f := str(with, "format", ""); f != "" {
		args = append(args, "--format", f)
	}
	out := str(with, "output", "")
	if out != "" {
		args = append(args, "--output", out)
	}
	for _, d := range list(with, "skip_dirs") {
		args = append(args, "--skip-dirs", d)
	}
	args = append(args, list(with, "args")...)
	args = append(args, target)
	cache := filepath.Join(j.r.WorkDir, "cache", "trivy")
	_ = os.MkdirAll(cache, 0o777)
	env := map[string]string{"TRIVY_CACHE_DIR": cache}
	err := j.runTool(ctx, i, st, with, extra, toolSpec{plugin: "trivy", bin: "trivy",
		image: "aquasec/trivy:latest", script: shJoin(args...), env: env, mounts: []string{cache}})
	if out != "" {
		rel, _ := filepath.Rel(j.wp.ws, filepath.Join(j.workdir(st), out))
		j.uploadArtifacts(context.WithoutCancel(ctx), []string{rel})
	}
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("trivy found %s issues in %s (or failed): %v", str(with, "severity", "HIGH,CRITICAL"), target, err)
	}
	return err
}

// ---- ssh ----

func (j *job) pluginSSH(ctx context.Context, st pipeline.Step, with map[string]any) error {
	hosts := list(with, "host")
	if len(hosts) == 0 {
		return fmt.Errorf("ssh: 'host' is required")
	}
	user := str(with, "user", "")
	if user == "" {
		return fmt.Errorf("ssh: 'user' is required")
	}
	script := str(with, "script", "")
	uploads := list(with, "upload")
	if script == "" && len(uploads) == 0 {
		return fmt.Errorf("ssh: set 'script' and/or 'upload'")
	}
	var auth []ssh.AuthMethod
	if k := str(with, "key", ""); k != "" {
		var signer ssh.Signer
		var err error
		if p := str(with, "passphrase", ""); p != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(k), []byte(p))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(k))
		}
		if err != nil {
			return fmt.Errorf("ssh: invalid private key: %v", err)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if p := str(with, "password", ""); p != "" {
		auth = append(auth, ssh.Password(p))
	}
	if len(auth) == 0 {
		return fmt.Errorf("ssh: set 'key' (recommended) or 'password'")
	}
	hostKey, err := j.hostKeyCallback(with)
	if err != nil {
		return err
	}
	timeout := 30 * time.Second
	if d, err := time.ParseDuration(str(with, "connect_timeout", "30s")); err == nil {
		timeout = d
	}
	cfg := &ssh.ClientConfig{User: user, Auth: auth, HostKeyCallback: hostKey, Timeout: timeout}

	var prelude strings.Builder
	if envMap, ok := with["env"].(map[string]any); ok {
		for _, k := range sortedKeys(envMap) {
			if !validEnvName(k) {
				return fmt.Errorf("ssh: invalid env name %q", k)
			}
			fmt.Fprintf(&prelude, "export %s=%s\n", k, shQuote(fmt.Sprint(envMap[k])))
		}
	}
	for _, h := range hosts {
		addr := h
		if _, _, err := net.SplitHostPort(h); err != nil {
			addr = net.JoinHostPort(h, str(with, "port", "22"))
		}
		fmt.Fprintf(j.log, "\x1b[1m→ %s@%s\x1b[0m\n", user, addr)
		if err := j.sshHost(ctx, st, cfg, addr, uploads, prelude.String(), script); err != nil {
			return fmt.Errorf("ssh %s: %v", addr, err)
		}
	}
	return nil
}

func (j *job) hostKeyCallback(with map[string]any) (ssh.HostKeyCallback, error) {
	if kh := str(with, "known_hosts", ""); kh != "" {
		p := filepath.Join(j.wp.tmp, "known_hosts")
		if err := os.WriteFile(p, []byte(kh+"\n"), 0o600); err != nil {
			return nil, err
		}
		cb, err := knownhosts.New(p)
		if err != nil {
			return nil, fmt.Errorf("ssh: known_hosts: %v", err)
		}
		return cb, nil
	}
	if fp := str(with, "fingerprint", ""); fp != "" {
		return func(host string, _ net.Addr, key ssh.PublicKey) error {
			if got := ssh.FingerprintSHA256(key); got != fp {
				return fmt.Errorf("host key mismatch for %s: got %s, want %s", host, got, fp)
			}
			return nil
		}, nil
	}
	return func(host string, _ net.Addr, key ssh.PublicKey) error {
		fmt.Fprintf(j.log, "\x1b[33m! host key for %s not verified (%s %s); set 'fingerprint' or 'known_hosts' to pin it\x1b[0m\n",
			host, key.Type(), ssh.FingerprintSHA256(key))
		return nil
	}, nil
}

func (j *job) sshHost(ctx context.Context, st pipeline.Step, cfg *ssh.ClientConfig, addr string, uploads []string, prelude, script string) error {
	d := net.Dialer{Timeout: cfg.Timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return err
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()

	for _, u := range uploads {
		src, dest, ok := strings.Cut(u, ":")
		if !ok || dest == "" {
			return fmt.Errorf("upload %q must be 'local:remote_dir'", u)
		}
		local := filepath.Join(j.workdir(st), src)
		if filepath.IsAbs(src) {
			local = src
		}
		fmt.Fprintf(j.log, "\x1b[90m⇡ %s → %s\x1b[0m\n", src, dest)
		if err := sshUpload(client, local, dest); err != nil {
			return fmt.Errorf("upload %s: %v", src, err)
		}
	}
	if script == "" {
		return nil
	}
	for _, l := range strings.Split(strings.TrimSpace(script), "\n") {
		fmt.Fprintf(j.log, "\x1b[90m$ %s\x1b[0m\n", l)
	}
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdout, sess.Stderr = j.log, j.log
	sess.Stdin = strings.NewReader("set -e\n" + prelude + script + "\n")
	if err := sess.Run(`if command -v bash >/dev/null 2>&1; then exec bash -s; else exec sh -s; fi`); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ee, ok := err.(*ssh.ExitError); ok {
			return fmt.Errorf("remote script exited with code %d", ee.ExitStatus())
		}
		return err
	}
	return nil
}

// sshUpload streams a file or directory as a tar.gz and unpacks it into dest.
func sshUpload(client *ssh.Client, local, dest string) error {
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	pr, pw := io.Pipe()
	sess.Stdin = pr
	var stderr strings.Builder
	sess.Stderr = &stderr
	go func() {
		gz := gzip.NewWriter(pw)
		tw := tar.NewWriter(gz)
		base := local
		if !info.IsDir() {
			base = filepath.Dir(local)
		}
		err := filepath.WalkDir(local, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(base, p)
			if rel == "." {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			link := ""
			if fi.Mode()&fs.ModeSymlink != 0 {
				link, _ = os.Readlink(p)
			}
			hdr, err := tar.FileInfoHeader(fi, link)
			if err != nil {
				return err
			}
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if fi.Mode().IsRegular() {
				f, err := os.Open(p)
				if err != nil {
					return err
				}
				_, err = io.Copy(tw, f)
				f.Close()
				return err
			}
			return nil
		})
		if err == nil {
			err = tw.Close()
		}
		if err == nil {
			err = gz.Close()
		}
		pw.CloseWithError(err)
	}()
	q := shQuote(dest)
	if err := sess.Run("mkdir -p " + q + " && tar xzf - -C " + q); err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
