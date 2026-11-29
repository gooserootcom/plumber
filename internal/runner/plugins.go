package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"encoding/json"

	"goosecicd/internal/jenkins"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/plugins"
)

func str(m map[string]any, k, def string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	s := fmt.Sprint(v)
	if s == "" {
		return def
	}
	return s
}

func boolean(m map[string]any, k string) bool {
	switch v := m[k].(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(v)
		return b
	}
	return false
}

func list(m map[string]any, k string) []string {
	switch v := m[k].(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			out = append(out, fmt.Sprint(x))
		}
		return out
	case string:
		var out []string
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (j *job) usePlugin(ctx context.Context, i int, st pipeline.Step, with map[string]any, extra map[string]string) error {
	name := strings.TrimSpace(st.Uses)
	switch {
	case name == "checkout":
		return j.pluginCheckout(ctx, with)
	case name == "docker-build":
		return j.pluginDockerBuild(ctx, with)
	case name == "junit":
		failed, err := j.publishTests(ctx, list(with, "path"))
		if err != nil {
			return err
		}
		if failed > 0 && !boolean(with, "allow_failures") {
			return fmt.Errorf("%d test(s) failed", failed)
		}
		return nil
	case name == "upload-artifact":
		j.uploadArtifacts(ctx, list(with, "path"))
		return nil
	case name == "slack":
		return j.pluginSlack(ctx, with)
	case name == "http":
		return j.pluginHTTP(ctx, with)
	case name == "ssh":
		return j.pluginSSH(ctx, st, with)
	case name == "terraform":
		return j.pluginTerraform(ctx, i, st, with, extra)
	case name == "ansible":
		return j.pluginAnsible(ctx, i, st, with, extra)
	case name == "sonarqube":
		return j.pluginSonar(ctx, i, st, with, extra)
	case name == "trivy":
		return j.pluginTrivy(ctx, i, st, with, extra)
	case name == "jenkins":
		return j.jenkinsStep(ctx, i, str(with, "script", ""), list(with, "plugins"), extra)
	case strings.HasPrefix(name, "jenkins/"):
		step := strings.TrimPrefix(name, "jenkins/")
		return j.jenkinsStep(ctx, i, jenkins.StepCall(step, with), nil, extra)
	}
	src, ok := j.a.Plugins[name]
	if !ok {
		return fmt.Errorf("unknown plugin %q (built-ins: checkout, docker-build, junit, upload-artifact, slack, http, ssh, terraform, ansible, sonarqube, trivy, jenkins, jenkins/<step>)", name)
	}
	m, err := plugins.ParseManifest(src)
	if err != nil {
		return err
	}
	return j.runManifest(ctx, i, st, m, with, extra)
}

func (j *job) runManifest(ctx context.Context, i int, st pipeline.Step, m *plugins.Manifest, with map[string]any, extra map[string]string) error {
	inputs := map[string]string{}
	for k, in := range m.Inputs {
		v := str(with, k, in.Default)
		if in.Required && v == "" {
			return fmt.Errorf("plugin %s: input %q is required", m.Name, k)
		}
		inputs[k] = v
	}
	for k := range with {
		if _, ok := m.Inputs[k]; !ok {
			fmt.Fprintf(j.log, "\x1b[33m! plugin %s: unknown input %q ignored\x1b[0m\n", m.Name, k)
		}
	}
	// Plugin templates may use ${{ inputs.x }}.
	saved := j.ctx.Vars["inputs"]
	j.ctx.Vars["inputs"] = inputs
	defer func() { j.ctx.Vars["inputs"] = saved }()

	env := map[string]string{}
	for k, v := range m.Env {
		env[k] = j.interp(v)
	}
	for k, v := range inputs {
		env["INPUT_"+strings.ToUpper(strings.ReplaceAll(k, "-", "_"))] = v
	}
	for k, v := range extra {
		env[k] = v
	}
	if m.Jenkins != "" {
		return j.jenkinsStep(ctx, i, j.interp(m.Jenkins), nil, env)
	}
	script := j.interp(m.Run)
	if m.Image != "" {
		if !dockerReady() {
			return fmt.Errorf("plugin %s needs docker for image %s", m.Name, m.Image)
		}
		ex := &dockerExecutor{jobID: j.a.JobID*1000 + int64(i), image: j.interp(m.Image), mounts: []string{j.wp.ws, j.wp.tmp}}
		if err := ex.Prepare(ctx, j.log); err != nil {
			ex.Cleanup(j.log)
			return err
		}
		defer ex.Cleanup(j.log)
		path := filepath.Join(j.wp.tmp, fmt.Sprintf("plugin-%d.sh", i+1))
		if err := os.WriteFile(path, []byte(script+"\n"), 0o755); err != nil {
			return err
		}
		defer os.Remove(path)
		code, err := ex.Exec(ctx, path, j.workdir(st), j.stepEnv(i, env), j.log)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("plugin %s exited with code %d", m.Name, code)
		}
		return nil
	}
	code, err := j.runScript(ctx, i, script, j.stepEnv(i, env), j.workdir(st))
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("plugin %s exited with code %d", m.Name, code)
	}
	return nil
}

// jenkinsStep runs a pipeline snippet on the Jenkins bridge.
func (j *job) jenkinsStep(ctx context.Context, i int, script string, needPlugins []string, extra map[string]string) error {
	if j.a.Jenkins == nil || j.a.Jenkins.URL == "" {
		return fmt.Errorf("the Jenkins bridge is not configured (Settings → Jenkins bridge)")
	}
	if strings.TrimSpace(script) == "" {
		return fmt.Errorf("jenkins step needs a script")
	}
	c := jenkins.New(*j.a.Jenkins)
	if len(needPlugins) > 0 {
		installed, err := c.Plugins(ctx)
		if err != nil {
			return fmt.Errorf("jenkins bridge unreachable: %w", err)
		}
		have := map[string]bool{}
		for _, p := range installed {
			if p.Active {
				have[p.Name] = true
			}
		}
		var missing []string
		for _, p := range needPlugins {
			name, _, _ := strings.Cut(p, "@")
			if !have[name] {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("jenkins plugins not installed on the bridge: %s (install them under Plugins → Jenkins)", strings.Join(missing, ", "))
		}
	}
	env := j.stepEnv(i, extra)
	// Secrets are not forwarded to Jenkins unless referenced explicitly in the step env.
	for k := range env {
		if strings.HasPrefix(k, "GOOSE_OUTPUT") || k == "GOOSE_ENV" {
			delete(env, k)
		}
	}
	fmt.Fprintf(j.log, "\x1b[90mJenkins bridge: %s\x1b[0m\n", c.Config().URL)
	for _, l := range strings.Split(strings.TrimSpace(script), "\n") {
		fmt.Fprintf(j.log, "\x1b[90m» %s\x1b[0m\n", j.mask.Mask(l))
	}
	name := fmt.Sprintf("goose-%s-%d-%d-%d", sanitize(j.a.Pipeline), j.a.RunNumber, j.a.JobID, i+1)
	var timeout time.Duration
	result, err := c.Run(ctx, jenkins.RunRequest{JobName: name, Workspace: j.wp.ws, Script: script, Env: env, Timeout: timeout}, j.log)
	if err != nil {
		return err
	}
	switch result {
	case "SUCCESS":
		return nil
	case "UNSTABLE":
		fmt.Fprintf(j.log, "\x1b[33m! Jenkins reported UNSTABLE\x1b[0m\n")
		return fmt.Errorf("jenkins step finished UNSTABLE")
	default:
		return fmt.Errorf("jenkins step finished %s", result)
	}
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func (j *job) pluginCheckout(ctx context.Context, with map[string]any) error {
	repo := str(with, "repo", j.a.Repo.URL)
	if repo == "" {
		return fmt.Errorf("checkout: no repository configured")
	}
	cred := j.a.Repo.Credential
	if c := str(with, "credential", ""); c != "" {
		v, ok := j.a.Secrets[c]
		if !ok {
			return fmt.Errorf("checkout: secret %q not found", c)
		}
		cred = v
	}
	ref, commit := str(with, "ref", ""), ""
	if ref == "" && repo == j.a.Repo.URL {
		ref, commit = j.a.Repo.Branch, j.a.Repo.Commit
	}
	dest := filepath.Join(j.wp.ws, filepath.Clean("/"+str(with, "path", ".")))
	if dest != j.wp.ws {
		_ = os.RemoveAll(dest)
	} else {
		entries, _ := os.ReadDir(dest)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dest, e.Name()))
		}
	}
	depth, _ := strconv.Atoi(str(with, "depth", "50"))
	return gitCheckout(ctx, checkoutOpts{URL: repo, Ref: ref, Commit: commit, Credential: cred, Dir: dest, Depth: depth,
		Submodules: boolean(with, "submodules"), TmpDir: j.wp.tmp}, j.log)
}

func (j *job) pluginDockerBuild(ctx context.Context, with map[string]any) error {
	if !dockerReady() {
		return fmt.Errorf("docker-build: Docker is not available on this agent")
	}
	image := str(with, "image", "")
	if image == "" {
		return fmt.Errorf("docker-build: 'image' is required")
	}
	tags := list(with, "tags")
	if len(tags) == 0 {
		tags = []string{"latest"}
	}
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Dir = j.wp.ws
		cmd.Stdout, cmd.Stderr = j.log, j.log
		cmd.Env = append(os.Environ(), "DOCKER_BUILDKIT=1")
		return cmd.Run()
	}
	if reg := str(with, "registry", ""); reg != "" || str(with, "username", "") != "" {
		cmd := exec.CommandContext(ctx, "docker", "login", "--username", str(with, "username", ""), "--password-stdin", reg)
		cmd.Stdin = strings.NewReader(str(with, "password", ""))
		cmd.Stdout, cmd.Stderr = j.log, j.log
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("docker login failed")
		}
	}
	args := []string{"build", "-f", filepath.Join(j.wp.ws, str(with, "dockerfile", "Dockerfile"))}
	for _, t := range tags {
		args = append(args, "-t", image+":"+t)
	}
	if p := str(with, "platform", ""); p != "" {
		args = append(args, "--platform", p)
	}
	if ba, ok := with["build_args"].(map[string]any); ok {
		for _, k := range sortedKeys(ba) {
			args = append(args, "--build-arg", k+"="+fmt.Sprint(ba[k]))
		}
	}
	// The goosecicd label lets agent housekeeping remove the image after docker.image_days.
	args = append(args, "--label", DockerImageLabel, "--label", "org.opencontainers.image.revision="+j.a.Repo.Commit, filepath.Join(j.wp.ws, str(with, "context", ".")))
	if err := run(args...); err != nil {
		return fmt.Errorf("docker build failed")
	}
	if boolean(with, "push") {
		for _, t := range tags {
			if err := run("push", image+":"+t); err != nil {
				return fmt.Errorf("docker push %s:%s failed", image, t)
			}
		}
	}
	return nil
}

func (j *job) pluginSlack(ctx context.Context, with map[string]any) error {
	hook := str(with, "webhook", "")
	if hook == "" {
		return fmt.Errorf("slack: 'webhook' is required")
	}
	body, _ := json.Marshal(map[string]string{"text": str(with, "message", "")})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("slack: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("slack: HTTP %d %s", resp.StatusCode, b)
	}
	fmt.Fprintln(j.log, "Slack message sent")
	return nil
}

func (j *job) pluginHTTP(ctx context.Context, with map[string]any) error {
	u := str(with, "url", "")
	if u == "" {
		return fmt.Errorf("http: 'url' is required")
	}
	method := strings.ToUpper(str(with, "method", "POST"))
	req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(str(with, "body", "")))
	if err != nil {
		return err
	}
	if h, ok := with["headers"].(map[string]any); ok {
		for k, v := range h {
			req.Header.Set(k, fmt.Sprint(v))
		}
	}
	if req.Header.Get("Content-Type") == "" && str(with, "body", "") != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("http: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	fmt.Fprintf(j.log, "%s %s → %d\n%s\n", method, u, resp.StatusCode, strings.TrimSpace(string(b)))
	for _, c := range list(with, "expect") {
		if c == strconv.Itoa(resp.StatusCode) {
			return nil
		}
	}
	if _, set := with["expect"]; !set && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("http: unexpected status %d", resp.StatusCode)
}
