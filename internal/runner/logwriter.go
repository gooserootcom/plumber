package runner

import (
	"bytes"
	"context"
	"sync"
	"time"

	"goosecicd/internal/secrets"
)

// logWriter batches output, masks secrets line by line and ships it to the reporter.
type logWriter struct {
	ctx   context.Context
	rep   Reporter
	jobID int64
	mask  *secrets.Masker

	sendMu  sync.Mutex
	mu      sync.Mutex
	pending bytes.Buffer // complete or partial lines not yet sent
	sent    int64
	stop    chan struct{}
	done    chan struct{}
}

func newLogWriter(ctx context.Context, rep Reporter, jobID int64, mask *secrets.Masker) *logWriter {
	w := &logWriter{ctx: ctx, rep: rep, jobID: jobID, mask: mask, stop: make(chan struct{}), done: make(chan struct{})}
	go w.loop()
	return w
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.pending.Write(p)
	big := w.pending.Len() > 64*1024
	w.mu.Unlock()
	if big {
		w.flush(false)
	}
	return len(p), nil
}

func (w *logWriter) loop() {
	defer close(w.done)
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	idle := 0
	for {
		select {
		case <-w.stop:
			w.flush(true)
			return
		case <-t.C:
			idle++
			// Partial lines (progress bars, prompts) are flushed after ~1s of silence.
			w.flush(idle >= 4)
		}
	}
}

// flush sends complete lines (or everything when all=true).
func (w *logWriter) flush(all bool) {
	w.sendMu.Lock() // keeps chunks in order across concurrent flushes
	defer w.sendMu.Unlock()
	w.mu.Lock()
	data := w.pending.Bytes()
	cut := len(data)
	if !all {
		cut = bytes.LastIndexByte(data, '\n') + 1
	}
	if cut <= 0 {
		w.mu.Unlock()
		return
	}
	chunk := []byte(w.mask.Mask(string(data[:cut])))
	rest := append([]byte(nil), data[cut:]...)
	w.pending.Reset()
	w.pending.Write(rest)
	w.sent += int64(len(chunk))
	w.mu.Unlock()
	_ = w.rep.Log(context.WithoutCancel(w.ctx), w.jobID, chunk)
}

// Offset returns the number of bytes shipped after a full flush.
func (w *logWriter) Offset() int64 {
	w.flush(true)
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sent
}

func (w *logWriter) Close() {
	close(w.stop)
	<-w.done
}
