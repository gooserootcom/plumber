package runner

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"goosecicd/internal/pipeline"
	"goosecicd/internal/secrets"
	"goosecicd/internal/store"
)

// Runner executes assignments.
type Runner struct {
	WorkDir  string // workspaces and caches
	Agent    string // agent name (exposed as GOOSE_AGENT)
	KeepWork bool   // keep workspaces after jobs (debugging)

	hk housekeeper // cleanup passes and running-job tracking
}

// job holds per-execution state.
type job struct {
	r    *Runner
	a    *Assignment
	rep  Reporter
	log  io.Writer  // where this step's output goes (the job log, or a buffer inside a parallel group)
	lw   *logWriter // the job log itself
	mask *secrets.Masker
	exec Executor
	wp   workPaths
	env  map[string]string // accumulated env (pipeline+job+GOOSE_ENV exports)
	ctx  *pipeline.Context

	steps   []store.StepState
	stepsMu *sync.Mutex // guards steps: parallel steps update their own entries concurrently
	inGroup bool        // running as a child of a parallel group (output is buffered)
	status  string      // success | failure | cancelled, for status functions
}

// setStep updates one step's state under the lock.
func (j *job) setStep(i int, f func(*store.StepState)) {
	j.stepsMu.Lock()
	f(&j.steps[i])
	j.stepsMu.Unlock()
}

// reportSteps sends a snapshot of all step states.
func (j *job) reportSteps(ctx context.Context) {
	j.stepsMu.Lock()
	snap := append([]store.StepState(nil), j.steps...)
	j.stepsMu.Unlock()
	_ = j.rep.Steps(context.WithoutCancel(ctx), j.a.JobID, snap)
}

// Execute runs one assignment to completion and reports its result.
func (r *Runner) Execute(parent context.Context, a *Assignment, rep Reporter) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	r.jobStarted(a.JobID)
	defer r.jobDone(a.JobID)

	vals := make([]string, 0, len(a.Secrets)+1)
	for _, v := range a.Secrets {
		vals = append(vals, v)
	}
	vals = append(vals, a.Repo.Credential)
	if a.Jenkins != nil {
		vals = append(vals, a.Jenkins.Token)
	}
	j := &job{r: r, a: a, rep: rep, mask: secrets.NewMasker(vals), status: "success", stepsMu: &sync.Mutex{}}
	j.lw = newLogWriter(ctx, rep, a.JobID, j.mask)
	j.log = j.lw

	// Heartbeats keep the lease alive and pick up cancellation.
	cancelled := make(chan struct{})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c, err := rep.Heartbeat(ctx, a.JobID)
				if err == nil && c {
					close(cancelled)
					cancel()
					return
				}
			}
		}
	}()

	timeout := a.Job.Timeout.D()
	if timeout == 0 {
		timeout = a.Defaults.Timeout.D()
	}
	if timeout == 0 {
		timeout = 60 * time.Minute
	}
	jctx, jcancel := context.WithTimeout(ctx, timeout)
	res := j.run(jctx)
	timedOut := errors.Is(jctx.Err(), context.DeadlineExceeded)
	jcancel()

	select {
	case <-cancelled:
		res = Result{Status: store.StatusCancelled, Error: "cancelled by user"}
	default:
		if timedOut {
			res = Result{Status: store.StatusFailed, Error: fmt.Sprintf("job timed out after %s", timeout)}
			fmt.Fprintf(j.log, "\n\x1b[31m✖ Job timed out after %s\x1b[0m\n", timeout)
		}
	}
	j.markRemainingSteps(res.Status)
	j.reportSteps(ctx)
	j.lw.Close()
	if !r.KeepWork && j.wp.root != "" {
		_ = os.RemoveAll(j.wp.root)
	}
	_ = rep.Complete(context.WithoutCancel(ctx), a.JobID, res)
}

func (j *job) run(ctx context.Context) Result {
	a := j.a
	fail := func(format string, args ...any) Result {
		msg := fmt.Sprintf(format, args...)
		fmt.Fprintf(j.log, "\x1b[31m✖ %s\x1b[0m\n", j.mask.Mask(msg))
		return Result{Status: store.StatusFailed, Error: j.mask.Mask(msg)}
	}
	var err error
	j.wp, err = newWorkPaths(j.r.WorkDir, a.JobID)
	if err != nil {
		return fail("workspace: %v", err)
	}

	j.buildContext()
	// A parallel group contributes one entry per child step, tagged with the group.
	j.steps = make([]store.StepState, 0, len(a.Job.Steps)+2)
	for gi, s := range a.Job.Steps {
		if !s.IsGroup() {
			j.steps = append(j.steps, store.StepState{Name: s.Label(), Status: store.StatusPending})
			continue
		}
		group := firstNonEmpty(s.Name, fmt.Sprintf("parallel-%d", gi+1))
		for _, c := range s.Parallel {
			j.steps = append(j.steps, store.StepState{Name: c.Label(), Status: store.StatusPending, Group: group})
		}
	}

	fmt.Fprintf(j.log, "\x1b[1;38;5;197m◆ Plumber\x1b[0m %s #%d · job \x1b[1m%s\x1b[0m · attempt %d · agent %s\n",
		a.Pipeline, a.RunNumber, a.Key, a.Attempt, j.r.Agent)

	// Environment.
	j.env = map[string]string{}
	for k, v := range a.Env {
		j.env[k] = j.interp(v)
	}
	for k, v := range a.Job.Env {
		j.env[k] = j.interp(v)
	}
	j.ctx.Vars["env"] = j.env

	// Executor.
	image := j.interp(firstNonEmpty(a.Job.Image, a.Defaults.Image))
	shell := firstNonEmpty(a.Job.Shell, a.Defaults.Shell)
	if image != "" {
		if !dockerReady() {
			return fail("job requires image %q but Docker is not available on agent %s", image, j.r.Agent)
		}
		var svcs []pipeline.Service
		for _, s := range a.Job.Services {
			env := map[string]string{}
			for k, v := range s.Env {
				env[k] = j.interp(v)
			}
			svcs = append(svcs, pipeline.Service{Image: j.interp(s.Image), Alias: s.Alias, Env: env})
		}
		j.exec = &dockerExecutor{jobID: a.JobID, image: image, shell: shell, mounts: []string{j.wp.ws, j.wp.tmp}, services: svcs}
	} else {
		if len(a.Job.Services) > 0 {
			return fail("services require an image (docker executor)")
		}
		j.exec = &shellExecutor{shell: shell}
	}
	fmt.Fprintf(j.log, "\x1b[90mExecutor: %s%s · workspace %s\x1b[0m\n", j.exec.Name(), map[bool]string{true: " (" + image + ")", false: ""}[image != ""], j.wp.ws)

	// Checkout.
	if a.Repo.LocalPath != "" && (a.Job.Checkout == nil || *a.Job.Checkout) {
		j.section("Copy local workspace")
		n, err := copyDir(a.Repo.LocalPath, j.wp.ws)
		if err != nil {
			return fail("copy workspace: %v", err)
		}
		fmt.Fprintf(j.log, "Copied %d files from %s\n", n, a.Repo.LocalPath)
	} else if a.Repo.URL != "" && (a.Job.Checkout == nil || *a.Job.Checkout) {
		j.section("Checkout")
		ref := a.Repo.Branch
		if a.Repo.Tag != "" {
			ref = "refs/tags/" + a.Repo.Tag
		}
		err := gitCheckout(ctx, checkoutOpts{URL: a.Repo.URL, Ref: ref, Commit: a.Repo.Commit, Credential: a.Repo.Credential,
			Dir: j.wp.ws, Depth: 50, TmpDir: j.wp.tmp}, j.log)
		if err != nil {
			return fail("checkout: %v", err)
		}
	}

	// Cache restore.
	var cacheFile string
	cacheHit := false
	if c := a.Job.Cache; c != nil && len(c.Paths) > 0 {
		key := j.interp(c.Key)
		if key == "" {
			key = a.Key
		}
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d/%s", a.PipelineID, key)))
		cacheFile = filepath.Join(j.r.WorkDir, "cache", fmt.Sprint(a.PipelineID), hex.EncodeToString(sum[:12])+".tgz")
		if _, err := os.Stat(cacheFile); err == nil {
			n, err := untar(cacheFile, j.wp.ws)
			if err == nil {
				cacheHit = true
				now := time.Now()
				_ = os.Chtimes(cacheFile, now, now) // housekeeping prunes by last use
				fmt.Fprintf(j.log, "\x1b[32m✔ Cache hit\x1b[0m %s (%d files)\n", key, n)
			}
		} else {
			fmt.Fprintf(j.log, "\x1b[90mCache miss: %s\x1b[0m\n", key)
		}
	}

	if err := j.exec.Prepare(ctx, j.log); err != nil {
		j.exec.Cleanup(j.log)
		return fail("prepare executor: %v", err)
	}
	defer j.exec.Cleanup(j.log)

	// Steps.
	var firstErr string
	i := 0 // index into j.steps (a group takes one entry per child)
	for _, st := range a.Job.Steps {
		if ctx.Err() != nil {
			j.status = "cancelled"
		}
		if st.IsGroup() {
			base := i
			i += len(st.Parallel)
			run, err := j.shouldRun(st)
			if err != nil || !run {
				for k := range st.Parallel {
					j.setStep(base+k, func(s *store.StepState) { s.Status = store.StatusSkipped })
				}
				if err != nil {
					j.status = "failure"
					firstErr = fmt.Sprintf("step %q: %v", st.Label(), err)
					fmt.Fprintf(j.log, "\x1b[31m✖ %s\x1b[0m\n", firstErr)
				}
				continue
			}
			ok, msg := j.runGroup(ctx, base, st)
			if !ok {
				if st.ContinueOnError {
					fmt.Fprintf(j.log, "\x1b[33m! Parallel group failed but continue_on_error is set\x1b[0m\n")
					continue
				}
				if ctx.Err() != nil {
					j.status = "cancelled"
				} else {
					j.status = "failure"
				}
				if firstErr == "" {
					firstErr = msg
				}
			}
			continue
		}
		idx := i
		i++
		run, err := j.shouldRun(st)
		if err != nil {
			j.setStep(idx, func(s *store.StepState) { s.Status = store.StatusFailed })
			j.status = "failure"
			firstErr = fmt.Sprintf("step %q: %v", st.Label(), err)
			fmt.Fprintf(j.log, "\x1b[31m✖ %s\x1b[0m\n", firstErr)
			continue
		}
		if !run {
			j.setStep(idx, func(s *store.StepState) { s.Status = store.StatusSkipped })
			continue
		}
		ok, msg := j.runStep(ctx, idx, st)
		if !ok {
			if st.ContinueOnError {
				fmt.Fprintf(j.log, "\x1b[33m! Step failed but continue_on_error is set\x1b[0m\n")
				continue
			}
			if ctx.Err() != nil {
				j.status = "cancelled"
			} else {
				j.status = "failure"
			}
			if firstErr == "" {
				firstErr = msg
			}
		}
	}

	pctx := context.WithoutCancel(ctx)
	// Test reports.
	if len(a.Job.Tests) > 0 {
		failed, err := j.publishTests(pctx, a.Job.Tests)
		if err != nil {
			fmt.Fprintf(j.log, "\x1b[33m! test reports: %v\x1b[0m\n", err)
		}
		if failed > 0 && j.status == "success" {
			j.status = "failure"
			firstErr = fmt.Sprintf("%d test(s) failed", failed)
		}
	}
	// Artifacts are uploaded even on failure (logs, screenshots…).
	if len(a.Job.Artifacts) > 0 {
		j.uploadArtifacts(pctx, a.Job.Artifacts)
	}
	// Cache save on success.
	if cacheFile != "" && !cacheHit && j.status == "success" {
		var paths []string
		for _, p := range a.Job.Cache.Paths {
			paths = append(paths, j.interp(p))
		}
		if n, err := tarPaths(j.wp.ws, paths, cacheFile); err == nil {
			fmt.Fprintf(j.log, "\x1b[90mCache saved (%d files)\x1b[0m\n", n)
		} else {
			fmt.Fprintf(j.log, "\x1b[33m! cache save failed: %v\x1b[0m\n", err)
		}
	}

	outputs := readKV(filepath.Join(j.wp.tmp, "outputs"))
	switch j.status {
	case "success":
		fmt.Fprintf(j.log, "\n\x1b[1;32m✔ Job succeeded\x1b[0m\n")
		return Result{Status: store.StatusSuccess, Outputs: outputs}
	case "cancelled":
		return Result{Status: store.StatusCancelled, Error: "cancelled", Outputs: outputs}
	}
	fmt.Fprintf(j.log, "\n\x1b[1;31m✖ Job failed\x1b[0m\n")
	return Result{Status: store.StatusFailed, Error: j.mask.Mask(firstErr), Outputs: outputs}
}

func (j *job) buildContext() {
	vars := map[string]any{}
	for k, v := range j.a.Vars {
		vars[k] = v
	}
	if _, ok := vars["matrix"]; !ok {
		vars["matrix"] = map[string]string{}
	}
	vars["secrets"] = j.a.Secrets
	vars["workspace"] = j.wp.ws
	vars["status"] = "success"
	j.ctx = &pipeline.Context{Vars: vars, Funcs: map[string]func([]any) (any, error){
		"hashFiles": func(args []any) (any, error) {
			var pats []string
			for _, a := range args {
				pats = append(pats, fmt.Sprint(a))
			}
			return hashFiles(j.wp.ws, pats), nil
		},
	}}
}

func (j *job) interp(s string) string {
	if !pipeline.HasInterpolation(s) {
		return s
	}
	out, err := pipeline.Interpolate(s, j.ctx)
	if err != nil {
		fmt.Fprintf(j.log, "\x1b[33m! expression: %v\x1b[0m\n", err)
	}
	return out
}

func (j *job) interpAny(v any) any {
	switch x := v.(type) {
	case string:
		return j.interp(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = j.interpAny(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = j.interpAny(e)
		}
		return out
	}
	return v
}

func (j *job) shouldRun(st pipeline.Step) (bool, error) {
	j.ctx.Vars["status"] = j.status
	cond := st.If
	if cond == "" {
		return j.status == "success", nil
	}
	ok, err := pipeline.EvalBool(cond, j.ctx)
	if err != nil {
		return false, err
	}
	if !pipeline.HasStatusFunc(cond) {
		ok = ok && j.status == "success"
	}
	return ok, nil
}

func (j *job) section(title string) {
	fmt.Fprintf(j.log, "\n\x1b[1;36m▸ %s\x1b[0m\n", title)
}

func (j *job) runStep(ctx context.Context, i int, st pipeline.Step) (bool, string) {
	now := time.Now().UTC()
	var offset int64 = -1
	if !j.inGroup { // inside a group the offset is set when the buffered output is written
		offset = j.lw.Offset()
	}
	j.setStep(i, func(s *store.StepState) {
		if offset >= 0 {
			s.LogOffset = offset
		}
		s.Status = store.StatusRunning
		s.StartedAt = &now
	})
	j.reportSteps(ctx)
	j.section(st.Label())

	attempts := st.Retry + 1
	var ok bool
	var msg string
	var code int
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			fmt.Fprintf(j.log, "\x1b[33m↻ Retrying step (attempt %d/%d)\x1b[0m\n", attempt, attempts)
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		sctx, cancel := ctx, context.CancelFunc(func() {})
		if st.Timeout > 0 {
			sctx, cancel = context.WithTimeout(ctx, st.Timeout.D())
		}
		code, msg = j.execStep(sctx, i, st)
		if errors.Is(sctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			msg = fmt.Sprintf("step %q timed out after %s", st.Label(), st.Timeout.D())
			fmt.Fprintf(j.log, "\x1b[31m✖ %s\x1b[0m\n", msg)
		}
		cancel()
		ok = code == 0 && msg == ""
		if ok || ctx.Err() != nil {
			break
		}
	}
	end := time.Now().UTC()
	status := store.StatusSuccess
	switch {
	case ok:
	case ctx.Err() != nil:
		status = store.StatusCancelled
	default:
		status = store.StatusFailed
		if msg == "" {
			msg = fmt.Sprintf("step %q exited with code %d", st.Label(), code)
		}
		fmt.Fprintf(j.log, "\x1b[31m✖ %s\x1b[0m\n", msg)
	}
	j.setStep(i, func(s *store.StepState) { s.FinishedAt, s.ExitCode, s.Status = &end, code, status })
	j.reportSteps(ctx)
	return ok, msg
}

// stepEnv assembles env for a step.
func (j *job) stepEnv(i int, extra map[string]string) map[string]string {
	a := j.a
	env := map[string]string{
		"CI": "true", "GOOSE": "true", "GOOSE_CI": "true",
		"GOOSE_PIPELINE": a.Pipeline, "GOOSE_RUN_ID": strconv.FormatInt(a.RunID, 10),
		"GOOSE_RUN_NUMBER": strconv.FormatInt(a.RunNumber, 10), "GOOSE_JOB": a.Key, "GOOSE_JOB_ID": strconv.FormatInt(a.JobID, 10),
		"GOOSE_BRANCH": a.Repo.Branch, "GOOSE_TAG": a.Repo.Tag, "GOOSE_COMMIT": a.Repo.Commit,
		"GOOSE_WORKSPACE": j.wp.ws, "GOOSE_AGENT": j.r.Agent, "GOOSE_SERVER_URL": a.ServerURL,
		"GOOSE_OUTPUT": filepath.Join(j.wp.tmp, "outputs"), "GOOSE_ENV": filepath.Join(j.wp.tmp, "env"),
		"GOOSE_ATTEMPT": strconv.Itoa(a.Attempt), "GOOSE_STEP": strconv.Itoa(i + 1),
		// Jenkins-compatible names ease migration.
		"BUILD_NUMBER": strconv.FormatInt(a.RunNumber, 10), "JOB_NAME": a.Pipeline, "WORKSPACE": j.wp.ws,
		"BRANCH_NAME": a.Repo.Branch, "GIT_COMMIT": a.Repo.Commit,
	}
	for k, v := range StrMap(a.Vars["matrix"]) {
		env["MATRIX_"+strings.ToUpper(k)] = v
	}
	for k, v := range StrMap(a.Vars["params"]) {
		env["PARAM_"+strings.ToUpper(k)] = v
	}
	// Exports from earlier steps.
	for k, v := range readKV(filepath.Join(j.wp.tmp, "env")) {
		j.env[k] = v
	}
	for k, v := range j.env {
		env[k] = v
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func (j *job) workdir(st pipeline.Step) string {
	wd := j.wp.ws
	if d := firstNonEmpty(st.WorkDir, j.a.Job.WorkDir); d != "" {
		d = j.interp(d)
		if filepath.IsAbs(d) {
			return d
		}
		wd = filepath.Join(wd, d)
		_ = os.MkdirAll(wd, 0o755)
	}
	return wd
}

// runScript writes a script to tmp and executes it.
func (j *job) runScript(ctx context.Context, i int, script string, env map[string]string, wd string) (int, error) {
	path := filepath.Join(j.wp.tmp, fmt.Sprintf("step-%d.sh", i+1))
	if err := os.WriteFile(path, []byte(script+"\n"), 0o755); err != nil {
		return -1, err
	}
	defer os.Remove(path)
	return j.exec.Exec(ctx, path, wd, env, j.log)
}

func (j *job) execStep(ctx context.Context, i int, st pipeline.Step) (int, string) {
	extra := map[string]string{}
	for k, v := range st.Env {
		extra[k] = j.interp(v)
	}
	if st.Run != "" {
		script := j.interp(st.Run)
		for _, l := range strings.Split(strings.TrimSpace(script), "\n") {
			fmt.Fprintf(j.log, "\x1b[90m$ %s\x1b[0m\n", j.mask.Mask(l))
		}
		code, err := j.runScript(ctx, i, script, j.stepEnv(i, extra), j.workdir(st))
		if err != nil && ctx.Err() == nil {
			return code, err.Error()
		}
		return code, ""
	}
	with := map[string]any{}
	for k, v := range st.With {
		with[k] = j.interpAny(v)
	}
	err := j.usePlugin(ctx, i, st, with, extra)
	if err != nil {
		if ctx.Err() != nil {
			return -1, ""
		}
		return 1, j.mask.Mask(err.Error())
	}
	return 0, ""
}

func (j *job) markRemainingSteps(final string) {
	j.stepsMu.Lock()
	defer j.stepsMu.Unlock()
	for i := range j.steps {
		switch j.steps[i].Status {
		case store.StatusPending:
			j.steps[i].Status = store.StatusSkipped
		case store.StatusRunning:
			if final == store.StatusCancelled {
				j.steps[i].Status = store.StatusCancelled
			} else {
				j.steps[i].Status = store.StatusFailed
			}
		}
	}
}

func (j *job) uploadArtifacts(ctx context.Context, patterns []string) {
	var pats []string
	for _, p := range patterns {
		pats = append(pats, j.interp(p))
	}
	files, err := globFiles(j.wp.ws, pats)
	if err != nil || len(files) == 0 {
		fmt.Fprintf(j.log, "\x1b[33m! No artifacts matched %s\x1b[0m\n", strings.Join(pats, ", "))
		return
	}
	if len(files) > 500 {
		fmt.Fprintf(j.log, "\x1b[33m! %d files matched; uploading the first 500 (archive them for more)\x1b[0m\n", len(files))
		files = files[:500]
	}
	var total int64
	for _, f := range files {
		full := filepath.Join(j.wp.ws, f)
		fh, err := os.Open(full)
		if err != nil {
			continue
		}
		st, _ := fh.Stat()
		err = j.rep.Artifact(ctx, j.a.JobID, f, fh, st.Size())
		fh.Close()
		if err != nil {
			fmt.Fprintf(j.log, "\x1b[33m! upload %s: %v\x1b[0m\n", f, err)
			continue
		}
		total += st.Size()
	}
	fmt.Fprintf(j.log, "\x1b[90mUploaded %d artifact(s), %s\x1b[0m\n", len(files), humanBytes(total))
}

func (j *job) publishTests(ctx context.Context, patterns []string) (failed int, err error) {
	var pats []string
	for _, p := range patterns {
		pats = append(pats, j.interp(p))
	}
	files, err := globFiles(j.wp.ws, pats)
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, fmt.Errorf("no report files matched %s", strings.Join(pats, ", "))
	}
	var all []store.TestCase
	for _, f := range files {
		cases, err := parseJUnit(filepath.Join(j.wp.ws, f))
		if err != nil {
			fmt.Fprintf(j.log, "\x1b[33m! %v\x1b[0m\n", err)
			continue
		}
		all = append(all, cases...)
	}
	quarantined := map[string]bool{}
	for _, k := range j.a.Quarantined {
		quarantined[k] = true
	}
	counts := map[string]int{}
	var ignored []string
	for i := range all {
		c := &all[i]
		counts[c.Status]++
		if quarantined[store.TestKey(c.Suite, c.Name)] {
			c.Quarantined = true
			if c.Status == "failed" {
				counts["quarantined"]++
				ignored = append(ignored, c.Name)
			}
		}
	}
	fmt.Fprintf(j.log, "\x1b[1mTests:\x1b[0m %d passed, \x1b[31m%d failed\x1b[0m, %d skipped\n", counts["passed"], counts["failed"], counts["skipped"])
	if len(ignored) > 0 {
		fmt.Fprintf(j.log, "\x1b[33m! %d failure(s) ignored because the test is quarantined: %s\x1b[0m\n", len(ignored), strings.Join(ignored, ", "))
	}
	blocking := counts["failed"] - counts["quarantined"]
	if len(all) > 0 {
		if err := j.rep.Tests(ctx, j.a.JobID, all); err != nil {
			return blocking, err
		}
	}
	return blocking, nil
}

func readKV(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	var heredocKey, heredocEnd string
	var heredoc []string
	for sc.Scan() {
		line := sc.Text()
		if heredocKey != "" {
			if line == heredocEnd {
				out[heredocKey] = strings.Join(heredoc, "\n")
				heredocKey, heredoc = "", nil
				continue
			}
			heredoc = append(heredoc, line)
			continue
		}
		// KEY<<EOF multi-line syntax (GitHub Actions compatible).
		if k, d, ok := strings.Cut(line, "<<"); ok && !strings.Contains(k, "=") {
			heredocKey, heredocEnd = strings.TrimSpace(k), strings.TrimSpace(d)
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) != "" {
			out[strings.TrimSpace(k)] = v
		}
	}
	return out
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// StrMap converts map[string]string or a JSON-decoded map[string]any to map[string]string.
func StrMap(v any) map[string]string {
	switch m := v.(type) {
	case map[string]string:
		return m
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, x := range m {
			out[k] = fmt.Sprint(x)
		}
		return out
	}
	return map[string]string{}
}
