package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"goosecicd/internal/pipeline"
)

// Executor runs step scripts in some environment.
type Executor interface {
	Name() string
	// Prepare sets up the environment (pull image, start services...).
	Prepare(ctx context.Context, out io.Writer) error
	// Exec runs a script file; returns its exit code.
	Exec(ctx context.Context, scriptPath, workdir string, env map[string]string, out io.Writer) (int, error)
	// Cleanup releases resources.
	Cleanup(out io.Writer)
}

// DockerAvailable reports whether the docker CLI can reach a daemon.
func DockerAvailable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "version", "--format", "{{.Server.Version}}").Run() == nil
}

var dockerOnce sync.Once
var dockerOK bool

func dockerReady() bool {
	dockerOnce.Do(func() { dockerOK = DockerAvailable() })
	return dockerOK
}

// ---- shell executor ----

type shellExecutor struct{ shell string }

func (e *shellExecutor) Name() string { return "shell" }

func (e *shellExecutor) Prepare(context.Context, io.Writer) error { return nil }

func (e *shellExecutor) Exec(ctx context.Context, script, workdir string, env map[string]string, out io.Writer) (int, error) {
	shell, args := shellCommand(e.shell, script)
	cmd := exec.Command(shell, args...)
	cmd.Dir = workdir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = mergeEnv(os.Environ(), env)
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return exitCode(err)
	case <-ctx.Done():
		killProcessGroup(cmd)
		<-done
		return -1, ctx.Err()
	}
}

func (e *shellExecutor) Cleanup(io.Writer) {}

func shellCommand(shell, script string) (string, []string) {
	switch shell {
	case "", "bash":
		if p, err := exec.LookPath("bash"); err == nil {
			return p, []string{"-eo", "pipefail", script}
		}
		return "sh", []string{"-e", script}
	case "sh":
		return "sh", []string{"-e", script}
	case "pwsh", "powershell":
		return shell, []string{"-NoProfile", "-NonInteractive", "-File", script}
	case "python", "python3":
		return shell, []string{script}
	}
	return shell, []string{script}
}

func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), nil
	}
	return -1, err
}

func mergeEnv(base []string, env map[string]string) []string {
	out := make([]string, 0, len(base)+len(env))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, override := env[k]; !override {
			out = append(out, kv)
		}
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

// ---- docker executor ----

type dockerExecutor struct {
	jobID    int64
	image    string
	shell    string
	mounts   []string // host paths mounted at the same path
	services []pipeline.Service
	pull     bool

	container string
	network   string
	svcIDs    []string
}

func (e *dockerExecutor) Name() string { return "docker" }

func (e *dockerExecutor) Prepare(ctx context.Context, out io.Writer) error {
	e.container = fmt.Sprintf("goose-job-%d-%d", e.jobID, time.Now().UnixNano()%100000)
	if !imagePresent(ctx, e.image) || e.pull {
		fmt.Fprintf(out, "\x1b[90mPulling %s…\x1b[0m\n", e.image)
		if err := dockerRun(ctx, out, "pull", "-q", e.image); err != nil {
			if !imagePresent(ctx, e.image) {
				return fmt.Errorf("pull %s: %w", e.image, err)
			}
		}
	}
	if len(e.services) > 0 {
		e.network = e.container + "-net"
		if err := dockerRun(ctx, nil, "network", "create", e.network); err != nil {
			return err
		}
		for i, s := range e.services {
			alias := s.Alias
			if alias == "" {
				alias = serviceAlias(s.Image)
			}
			name := fmt.Sprintf("%s-svc%d", e.container, i)
			args := []string{"run", "-d", "--name", name, "--network", e.network, "--network-alias", alias, "--label", "goosecicd=service"}
			for k, v := range s.Env {
				args = append(args, "-e", k+"="+v)
			}
			args = append(args, s.Image)
			fmt.Fprintf(out, "\x1b[90mStarting service %s (%s)…\x1b[0m\n", alias, s.Image)
			if err := dockerRun(ctx, out, args...); err != nil {
				return fmt.Errorf("service %s: %w", s.Image, err)
			}
			e.svcIDs = append(e.svcIDs, name)
		}
	}
	args := []string{"run", "-d", "--name", e.container, "--label", "goosecicd=job", "--entrypoint", "sh"}
	if e.network != "" {
		args = append(args, "--network", e.network)
	}
	for _, m := range e.mounts {
		args = append(args, "-v", m+":"+m)
	}
	if dockerSocket() != "" {
		// Allow docker CLI usage inside job containers (docker-in-docker via socket).
		args = append(args, "-v", "/var/run/docker.sock:/var/run/docker.sock")
	}
	args = append(args, e.image, "-c", "trap 'exit 0' TERM INT; while :; do sleep 3600 & wait $!; done")
	if err := dockerRun(ctx, out, args...); err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	return nil
}

func (e *dockerExecutor) Exec(ctx context.Context, script, workdir string, env map[string]string, out io.Writer) (int, error) {
	args := []string{"exec", "-i", "-w", workdir}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+env[k])
	}
	runner := `if command -v bash >/dev/null 2>&1; then exec bash -eo pipefail "$0"; else exec sh -e "$0"; fi`
	if e.shell == "sh" {
		runner = `exec sh -e "$0"`
	} else if e.shell != "" && e.shell != "bash" {
		runner = `exec ` + e.shell + ` "$0"`
	}
	args = append(args, e.container, "sh", "-c", runner, script)
	cmd := exec.Command("docker", args...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return exitCode(err)
	case <-ctx.Done():
		// Kill everything inside the container started by this exec.
		_ = exec.Command("docker", "exec", e.container, "sh", "-c", "kill -TERM -1 2>/dev/null || true").Run()
		_ = cmd.Process.Kill()
		<-done
		return -1, ctx.Err()
	}
}

func (e *dockerExecutor) Cleanup(out io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if e.container != "" {
		_ = dockerRun(ctx, nil, "rm", "-f", e.container)
	}
	for _, id := range e.svcIDs {
		_ = dockerRun(ctx, nil, "rm", "-f", "-v", id)
	}
	if e.network != "" {
		_ = dockerRun(ctx, nil, "network", "rm", e.network)
	}
}

func imagePresent(ctx context.Context, image string) bool {
	return exec.CommandContext(ctx, "docker", "image", "inspect", image).Run() == nil
}

func dockerRun(ctx context.Context, out io.Writer, args ...string) error {
	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(buf.String())
		if out != nil && msg != "" {
			fmt.Fprintln(out, msg)
		}
		return fmt.Errorf("docker %s: %v", args[0], err)
	}
	return nil
}

func dockerSocket() string {
	if _, err := os.Stat("/var/run/docker.sock"); err == nil {
		return "/var/run/docker.sock"
	}
	return ""
}

func serviceAlias(image string) string {
	name := image
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.IndexAny(name, ":@"); i >= 0 {
		name = name[:i]
	}
	return name
}

// workPaths are directories a job uses on the host.
type workPaths struct {
	root, ws, tmp string
}

func newWorkPaths(base string, jobID int64) (workPaths, error) {
	root := filepath.Join(base, "jobs", fmt.Sprint(jobID))
	_ = os.RemoveAll(root)
	p := workPaths{root: root, ws: filepath.Join(root, "ws"), tmp: filepath.Join(root, "tmp")}
	for _, d := range []string{p.ws, p.tmp} {
		if err := os.MkdirAll(d, 0o777); err != nil {
			return p, err
		}
		_ = os.Chmod(d, 0o777) // containers (and the Jenkins bridge) may run as other uids
	}
	return p, nil
}
