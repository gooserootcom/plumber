package runner

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"

	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

// syncBuffer collects one parallel step's output; the executor may write
// stdout and stderr from different goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

// inheritGroup applies the group's env and workdir to a child step.
func inheritGroup(g, c pipeline.Step) pipeline.Step {
	if len(g.Env) > 0 {
		env := make(map[string]string, len(g.Env)+len(c.Env))
		for k, v := range g.Env {
			env[k] = v
		}
		for k, v := range c.Env {
			env[k] = v
		}
		c.Env = env
	}
	if c.WorkDir == "" {
		c.WorkDir = g.WorkDir
	}
	return c
}

// child returns a copy of the job for one parallel step: output goes to its
// own buffer and it gets private copies of the mutable expression state.
func (j *job) child(out *syncBuffer) *job {
	cj := *j
	cj.log = out
	cj.inGroup = true
	cj.env = make(map[string]string, len(j.env))
	for k, v := range j.env {
		cj.env[k] = v
	}
	vars := make(map[string]any, len(j.ctx.Vars))
	for k, v := range j.ctx.Vars {
		vars[k] = v
	}
	vars["env"] = cj.env
	cj.ctx = &pipeline.Context{Vars: vars, Funcs: j.ctx.Funcs}
	return &cj
}

// runGroup runs the children of a parallel group at the same time. steps[base:]
// holds their states. Each child's output is buffered and written to the job log
// in declaration order, so every step keeps one contiguous log section.
func (j *job) runGroup(ctx context.Context, base int, g pipeline.Step) (bool, string) {
	n := len(g.Parallel)
	names := make([]string, n)
	for k, c := range g.Parallel {
		names[k] = c.Label()
	}
	j.section(firstNonEmpty(g.Name, "Parallel steps"))
	fmt.Fprintf(j.log, "\x1b[90mRunning %d steps in parallel: %s\x1b[0m\n", n, strings.Join(names, ", "))
	fmt.Fprintf(j.log, "\x1b[90mEach step's output is shown when it finishes.\x1b[0m\n")

	// Conditions are evaluated up front, before any child touches shared state.
	steps := make([]pipeline.Step, n)
	runs := make([]bool, n)
	var condErr string
	for k, c := range g.Parallel {
		steps[k] = inheritGroup(g, c)
		run, err := j.shouldRun(steps[k])
		if err != nil {
			msg := fmt.Sprintf("step %q: %v", c.Label(), err)
			fmt.Fprintf(j.log, "\x1b[31m✖ %s\x1b[0m\n", msg)
			j.setStep(base+k, func(s *store.StepState) { s.Status = store.StatusFailed })
			if condErr == "" {
				condErr = msg
			}
			continue
		}
		runs[k] = run
		if !run {
			j.setStep(base+k, func(s *store.StepState) { s.Status = store.StatusSkipped })
		}
	}
	start := j.lw.Offset()
	for k := range steps {
		j.setStep(base+k, func(s *store.StepState) { s.LogOffset = start })
	}

	gctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		ok  bool
		msg string
	}
	results := make([]result, n)
	bufs := make([]*syncBuffer, n)
	done := make([]chan struct{}, n)
	for k := range steps {
		bufs[k] = &syncBuffer{}
		done[k] = make(chan struct{})
		if !runs[k] {
			close(done[k])
			continue
		}
		go func(k int) {
			defer close(done[k])
			ok, msg := j.child(bufs[k]).runStep(gctx, base+k, steps[k])
			results[k] = result{ok, msg}
			if !ok && !steps[k].ContinueOnError && g.FailFast && gctx.Err() == nil {
				fmt.Fprintf(bufs[k], "\x1b[33m! fail_fast: cancelling the other parallel steps\x1b[0m\n")
				cancel()
			}
		}(k)
	}

	// Write each child's output in order as soon as it and those before it are done.
	for k := range steps {
		<-done[k]
		if !runs[k] {
			continue
		}
		off := j.lw.Offset()
		j.setStep(base+k, func(s *store.StepState) { s.LogOffset = off })
		_, _ = j.log.Write(bufs[k].Bytes())
	}
	j.reportSteps(ctx)

	// The first real failure wins over steps that fail_fast cancelled.
	firstErr, cancelledMsg := condErr, ""
	for k := range steps {
		if !runs[k] || results[k].ok || steps[k].ContinueOnError {
			continue
		}
		j.stepsMu.Lock()
		st := j.steps[base+k].Status
		j.stepsMu.Unlock()
		if st == store.StatusCancelled {
			if cancelledMsg == "" {
				cancelledMsg = fmt.Sprintf("step %q was cancelled", steps[k].Label())
			}
			continue
		}
		if firstErr == "" {
			firstErr = results[k].msg
		}
	}
	if firstErr == "" && cancelledMsg != "" && ctx.Err() == nil {
		firstErr = cancelledMsg
	}
	if firstErr != "" || ctx.Err() != nil {
		return false, firstErr
	}
	return true, ""
}
