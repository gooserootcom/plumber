package engine

import (
	"strings"
	"testing"

	"goosecicd/internal/store"
)

func TestApprovalTimeoutRejectsGate(t *testing.T) {
	e, r, jobs := runConfig(t, `
jobs:
  gate:
    approval: { message: "ship?", timeout: 1s }
    steps: [echo shipped]
  after:
    needs: gate
    if: failure()
    steps: [echo notified]
`)
	if r.Status != store.StatusFailed {
		t.Fatalf("run %s, want failed after the gate expired", r.Status)
	}
	got := map[string]*store.Job{}
	for _, j := range jobs {
		got[j.Key] = j
	}
	g := got["gate"]
	if g.Status != store.StatusFailed || !strings.Contains(g.Error, "approval timed out after 1s") {
		t.Errorf("gate = %s %q", g.Status, g.Error)
	}
	if got["after"].Status != store.StatusSuccess {
		t.Errorf("failure() job = %s, want success", got["after"].Status)
	}
	b, _ := e.Logs.Read(g.ID, 0)
	if !strings.Contains(string(b), "approval timed out") {
		t.Errorf("log should explain the timeout:\n%s", b)
	}
}
