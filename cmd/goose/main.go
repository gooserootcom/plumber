// Command goose is the Plumber server, agent and CLI in one binary.
//
//	goose server                     start the server (UI + API + built-in agent)
//	goose agent --server URL --token T   run a remote agent
//	goose run [goose.yml]            run a pipeline locally, no server needed
//	goose validate [goose.yml]       validate a pipeline file
//	goose import Jenkinsfile         convert a declarative Jenkinsfile to goose.yml
//	goose mcp --server URL --token T     MCP stdio bridge for AI assistants
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"goosecicd/internal/agent"
	"goosecicd/internal/api"
	"goosecicd/internal/auth"
	"goosecicd/internal/engine"
	"goosecicd/internal/logs"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/secrets"
	"goosecicd/internal/store"
	"goosecicd/web"
)

var version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "server":
		err = serverCmd(os.Args[2:])
	case "agent":
		err = agentCmd(os.Args[2:])
	case "run":
		err = runCmd(os.Args[2:])
	case "validate":
		err = validateCmd(os.Args[2:])
	case "import":
		err = importCmd(os.Args[2:])
	case "mcp":
		err = mcpCmd(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println("goose", version, runtime.GOOS+"/"+runtime.GOARCH)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `Plumber by Gooseroot: simple, powerful CI/CD with Jenkins plugin compatibility.

Usage:
  goose server   [--addr :8080] [--data ./goose-data]
  goose agent    --server URL --token TOKEN [--name NAME] [--labels a,b] [--capacity 2]
  goose run      [goose.yml] [--job ID] [--param k=v]
  goose validate [goose.yml]
  goose import   Jenkinsfile > goose.yml
  goose mcp      [--server URL] --token TOKEN   (MCP stdio bridge for AI assistants)
  goose version
`)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func serverCmd(args []string) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	addr := fs.String("addr", env("GOOSE_ADDR", ":8080"), "listen address")
	data := fs.String("data", env("GOOSE_DATA", "./goose-data"), "data directory")
	capacity := fs.Int("builtin-capacity", 4, "parallel jobs on the built-in agent (0 disables it)")
	labels := fs.String("builtin-labels", env("GOOSE_BUILTIN_LABELS", ""), "extra labels for the built-in agent")
	url := fs.String("url", env("GOOSE_URL", ""), "external URL (used in links, webhooks and agent setup)")
	level := fs.String("log-level", env("GOOSE_LOG_LEVEL", "info"), "debug|info|warn|error")
	fs.Parse(args)
	log := newLogger(*level)

	absData, err := filepath.Abs(*data)
	if err != nil {
		return err
	}
	for _, d := range []string{absData, filepath.Join(absData, "logs"), filepath.Join(absData, "work"), filepath.Join(absData, "artifacts")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	var key []byte
	if mk := os.Getenv("GOOSE_MASTER_KEY"); mk != "" {
		key = secrets.KeyFromPassphrase(mk)
	} else if key, err = secrets.LoadOrCreateKey(filepath.Join(absData, "master.key")); err != nil {
		return err
	}
	box, err := secrets.New(key)
	if err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(absData, "goose.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	lg, err := logs.New(filepath.Join(absData, "logs"))
	if err != nil {
		return err
	}
	ctx, cancel := signalContext()
	defer cancel()

	if *url != "" {
		_ = st.SetSetting(ctx, "server.url", *url)
	}
	if err := bootstrapAdmin(ctx, st, log); err != nil {
		return err
	}
	eng := engine.New(st, lg, box, absData, filepath.Join(absData, "work"), log)
	eng.Start(ctx)
	if *capacity > 0 {
		var extra []string
		if *labels != "" {
			extra = strings.Split(*labels, ",")
		}
		if err := eng.StartBuiltinAgent(ctx, "built-in", *capacity, extra, version); err != nil {
			return err
		}
	}
	srv := &api.Server{E: eng, S: st, Log: log, Version: version, UI: web.UI()}
	if srv.UI == nil {
		log.Warn("web UI not built; run `make web` (API still available)")
	}
	hs := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		_ = hs.Shutdown(sctx)
	}()
	log.Info("Plumber server listening", "addr", *addr, "data", absData, "url", eng.ServerURL(), "version", version)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// bootstrapAdmin creates an admin from GOOSE_ADMIN_USER/PASSWORD when the DB is empty.
// Without them the UI shows a first-run setup screen.
func bootstrapAdmin(ctx context.Context, st *store.Store, log *slog.Logger) error {
	n, err := st.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	user, pass := os.Getenv("GOOSE_ADMIN_USER"), os.Getenv("GOOSE_ADMIN_PASSWORD")
	if user == "" || pass == "" {
		log.Info("no users yet: open the UI to create the first admin account")
		return nil
	}
	hash, err := auth.HashPassword(pass)
	if err != nil {
		return err
	}
	log.Info("created admin user from environment", "user", user)
	return st.CreateUser(ctx, &store.User{Username: user, DisplayName: user, PasswordHash: hash, Role: store.RoleAdmin})
}

func agentCmd(args []string) error {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	host, _ := os.Hostname()
	server := fs.String("server", env("GOOSE_SERVER", ""), "server URL")
	token := fs.String("token", env("GOOSE_AGENT_TOKEN", ""), "registration token (from the Agents page)")
	name := fs.String("name", env("GOOSE_AGENT_NAME", host), "agent name")
	labels := fs.String("labels", env("GOOSE_AGENT_LABELS", ""), "comma separated labels")
	capacity := fs.Int("capacity", 2, "parallel jobs")
	work := fs.String("work", env("GOOSE_AGENT_WORK", "./goose-agent"), "work directory")
	level := fs.String("log-level", "info", "log level")
	fs.Parse(args)
	if *server == "" || *token == "" {
		return fmt.Errorf("--server and --token are required")
	}
	absWork, err := filepath.Abs(*work)
	if err != nil {
		return err
	}
	var ls []string
	for _, l := range strings.Split(*labels, ",") {
		if l = strings.TrimSpace(l); l != "" {
			ls = append(ls, l)
		}
	}
	ctx, cancel := signalContext()
	defer cancel()
	a := agent.New(agent.Config{Server: *server, Token: *token, Name: *name, Labels: ls, Capacity: *capacity, WorkDir: absWork,
		TokenFile: filepath.Join(absWork, ".agent-token"), Version: version, Log: newLogger(*level)})
	if err := a.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func readSpecFile(args []string) (string, []byte, error) {
	path := "goose.yml"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		path = args[0]
	}
	if _, err := os.Stat(path); err != nil && path == "goose.yml" {
		if _, err2 := os.Stat("goose.yaml"); err2 == nil {
			path = "goose.yaml"
		}
	}
	b, err := os.ReadFile(path)
	return path, b, err
}

func validateCmd(args []string) error {
	path, b, err := readSpecFile(args)
	if err != nil {
		return err
	}
	spec, err := pipeline.Parse(b)
	if err != nil {
		var ve *pipeline.ValidationError
		if errors.As(err, &ve) {
			fmt.Fprintf(os.Stderr, "✖ %s is invalid:\n", path)
			for _, p := range ve.Problems {
				fmt.Fprintln(os.Stderr, "  -", p)
			}
			os.Exit(1)
		}
		return err
	}
	fmt.Printf("✔ %s is valid: %d job(s), order: %s\n", path, len(spec.Jobs), strings.Join(spec.Order(), " → "))
	return nil
}

func importCmd(args []string) error {
	path := "Jenkinsfile"
	if len(args) > 0 {
		path = args[0]
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	y, warns, err := pipeline.ImportJenkinsfile(string(b))
	if err != nil {
		return err
	}
	for _, w := range warns {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	fmt.Print(y)
	return nil
}

type paramFlags map[string]string

func (p paramFlags) String() string { return "" }
func (p paramFlags) Set(v string) error {
	k, val, ok := strings.Cut(v, "=")
	if !ok {
		return fmt.Errorf("expected key=value")
	}
	p[k] = val
	return nil
}

// runCmd executes a pipeline locally with an ephemeral store and the built-in agent.
func runCmd(args []string) error {
	path, src, err := readSpecFile(args)
	if err != nil {
		return err
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = args[1:]
	}
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	params := paramFlags{}
	fs.Var(params, "param", "parameter key=value (repeatable)")
	only := fs.String("job", "", "run only this job (and nothing that depends on it)")
	branch := fs.String("branch", "local", "branch name exposed to the pipeline")
	keep := fs.Bool("keep", false, "keep the temporary data directory")
	fs.Parse(args)

	if *only != "" {
		spec, err := pipeline.Parse(src)
		if err != nil {
			return err
		}
		j, ok := spec.Jobs[*only]
		if !ok {
			return fmt.Errorf("no job %q in %s", *only, path)
		}
		j.Needs = nil
		spec.Jobs = map[string]*pipeline.Job{*only: j}
		src, err = marshalSpec(spec)
		if err != nil {
			return err
		}
	}
	if _, err := pipeline.Parse(src); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "goose-run-")
	if err != nil {
		return err
	}
	if !*keep {
		defer os.RemoveAll(tmp)
	} else {
		fmt.Fprintln(os.Stderr, "data dir:", tmp)
	}
	st, err := store.Open(filepath.Join(tmp, "goose.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	lg, _ := logs.New(filepath.Join(tmp, "logs"))
	box, _ := secrets.New(secrets.KeyFromPassphrase("local"))
	ctx, cancel := signalContext()
	defer cancel()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := engine.New(st, lg, box, tmp, filepath.Join(tmp, "work"), quiet)
	eng.Start(ctx)
	if err := eng.StartBuiltinAgent(ctx, "local", runtime.NumCPU(), nil, version); err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	// Secrets and variables for local runs come from GOOSE_SECRET_<NAME> and
	// GOOSE_VAR_<NAME> environment variables.
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if name, ok := strings.CutPrefix(k, "GOOSE_SECRET_"); ok {
			enc, _ := box.Seal(v)
			_ = st.PutSecret(ctx, &store.Secret{Name: name, ValueEnc: enc})
		} else if name, ok := strings.CutPrefix(k, "GOOSE_VAR_"); ok {
			_ = st.PutVariable(ctx, &store.Variable{Name: name, Value: v})
		}
	}
	p := &store.Pipeline{Name: filepath.Base(cwd), Branch: *branch, ConfigSource: "inline", Config: string(src), RepoURL: "local:" + cwd}
	if err := st.CreatePipeline(ctx, p); err != nil {
		return err
	}
	run, err := eng.Trigger(ctx, engine.TriggerRequest{PipelineID: p.ID, Trigger: "manual", Actor: "local", Branch: *branch, Params: params})
	if err != nil {
		return err
	}
	if run.Error != "" {
		return errors.New(run.Error)
	}
	return followRun(ctx, eng, run.ID)
}

// followRun prints job logs as they complete (prefixing lines with the job key).
func followRun(ctx context.Context, eng *engine.Engine, runID int64) error {
	offsets := map[int64]int64{}
	start := time.Now()
	for {
		select {
		case <-ctx.Done():
			_ = eng.CancelRun(context.Background(), runID, "local")
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		jobs, err := eng.Store.RunJobs(ctx, runID)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			b, _ := eng.Logs.Read(j.ID, offsets[j.ID])
			if len(b) == 0 {
				continue
			}
			// Only print whole lines so prefixes stay aligned.
			cut := strings.LastIndexByte(string(b), '\n') + 1
			if cut == 0 && !store.Terminal(j.Status) {
				continue
			}
			if cut == 0 {
				cut = len(b)
			}
			offsets[j.ID] += int64(cut)
			for _, line := range strings.SplitAfter(string(b[:cut]), "\n") {
				if line != "" {
					fmt.Printf("\x1b[38;5;197m%-18s\x1b[0m│ %s", trunc(j.Key, 18), line)
				}
			}
		}
		r, err := eng.Store.GetRun(ctx, runID)
		if err != nil {
			return err
		}
		if store.Terminal(r.Status) {
			allDone := true
			for _, j := range jobs {
				if !store.Terminal(j.Status) {
					allDone = false
				}
			}
			if !allDone {
				continue
			}
			fmt.Println()
			for _, j := range jobs {
				icon := map[string]string{"success": "\x1b[32m✔", "failed": "\x1b[31m✖", "skipped": "\x1b[90m○", "cancelled": "\x1b[90m⊘"}[j.Status]
				fmt.Printf("%s %-30s\x1b[0m %s %s\n", icon, j.Key, j.Status, j.Error)
			}
			fmt.Printf("\nRun %s in %s\n", r.Status, time.Since(start).Round(time.Millisecond))
			if r.Status != store.StatusSuccess {
				os.Exit(1)
			}
			return nil
		}
	}
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func marshalSpec(s *pipeline.Spec) ([]byte, error) {
	y, err := pipeline.Render(s, nil)
	return []byte(y), err
}
