package engine

import (
	"context"
	"sort"
	"time"

	"goosecicd/internal/store"
)

// FlakyWindow is how many recent runs of a pipeline the analysis looks at.
const FlakyWindow = 50

// FlakyTest summarises one test that both passed and failed recently.
type FlakyTest struct {
	Suite       string    `json:"suite"`
	Name        string    `json:"name"`
	Runs        int       `json:"runs"`         // results seen (passed + failed)
	Passed      int       `json:"passed"`       //
	Failed      int       `json:"failed"`       //
	Flips       int       `json:"flips"`        // pass↔fail changes, per job, in run order
	SameCommit  int       `json:"same_commit"`  // commits where it both passed and failed in the same job
	Score       float64   `json:"score"`        // 0..1, higher is flakier
	LastFailed  time.Time `json:"last_failed"`  //
	LastRun     int64     `json:"last_run"`     // run number of the last failure
	LastRunID   int64     `json:"last_run_id"`  //
	LastMessage string    `json:"last_message"` // failure message of the last failure
	Quarantined bool      `json:"quarantined"`
}

// TestHealth is the flaky-test report of a pipeline.
type TestHealth struct {
	Window      int                     `json:"window"` // runs analysed
	Analysed    int                     `json:"analysed"`
	Flaky       []FlakyTest             `json:"flaky"`
	Quarantined []store.QuarantinedTest `json:"quarantined"`
}

// TestHealth finds flaky tests in a pipeline's recent runs.
//
// A test counts as flaky when, in the same job (matrix combination), it both
// passed and failed on the same commit, or when its result flipped between pass
// and fail at least twice. Matrix variants are compared separately so a test
// that only fails on one platform isn't reported as flaky.
func (e *Engine) TestHealth(ctx context.Context, pipelineID int64) (*TestHealth, error) {
	hist, err := e.Store.TestHistory(ctx, pipelineID, FlakyWindow)
	if err != nil {
		return nil, err
	}
	quarantined, err := e.Store.QuarantinedTests(ctx, pipelineID)
	if err != nil {
		return nil, err
	}
	q := map[string]bool{}
	for _, t := range quarantined {
		q[store.TestKey(t.Suite, t.Name)] = true
	}
	return analyseFlaky(hist, q, quarantined), nil
}

func analyseFlaky(hist []store.TestOutcome, quarantined map[string]bool, list []store.QuarantinedTest) *TestHealth {
	type perJob struct {
		last    string
		commits map[string]map[string]bool // commit -> statuses
	}
	type acc struct {
		t    FlakyTest
		jobs map[string]*perJob
	}
	tests := map[string]*acc{}
	var order []string
	runs := map[int64]bool{}
	for _, o := range hist {
		if o.Status != "passed" && o.Status != "failed" {
			continue
		}
		runs[o.RunID] = true
		k := store.TestKey(o.Suite, o.Name)
		a := tests[k]
		if a == nil {
			a = &acc{t: FlakyTest{Suite: o.Suite, Name: o.Name, Quarantined: quarantined[k]}, jobs: map[string]*perJob{}}
			tests[k] = a
			order = append(order, k)
		}
		a.t.Runs++
		if o.Status == "passed" {
			a.t.Passed++
		} else {
			a.t.Failed++
			a.t.LastFailed, a.t.LastRun, a.t.LastRunID, a.t.LastMessage = o.At, o.RunNumber, o.RunID, o.Message
		}
		pj := a.jobs[o.JobKey]
		if pj == nil {
			pj = &perJob{commits: map[string]map[string]bool{}}
			a.jobs[o.JobKey] = pj
		}
		if pj.last != "" && pj.last != o.Status {
			a.t.Flips++
		}
		pj.last = o.Status
		if o.Commit != "" {
			if pj.commits[o.Commit] == nil {
				pj.commits[o.Commit] = map[string]bool{}
			}
			pj.commits[o.Commit][o.Status] = true
		}
	}
	h := &TestHealth{Window: FlakyWindow, Analysed: len(runs), Flaky: []FlakyTest{}, Quarantined: list}
	for _, k := range order {
		a := tests[k]
		for _, pj := range a.jobs {
			for _, st := range pj.commits {
				if st["passed"] && st["failed"] {
					a.t.SameCommit++
				}
			}
		}
		t := a.t
		if t.Passed == 0 || t.Failed == 0 || (t.SameCommit == 0 && t.Flips < 2) {
			continue
		}
		score := float64(2*t.SameCommit+t.Flips) / float64(t.Runs)
		if score > 1 {
			score = 1
		}
		t.Score = float64(int(score*100+0.5)) / 100
		h.Flaky = append(h.Flaky, t)
	}
	sort.SliceStable(h.Flaky, func(i, j int) bool {
		if h.Flaky[i].Score != h.Flaky[j].Score {
			return h.Flaky[i].Score > h.Flaky[j].Score
		}
		return h.Flaky[i].LastFailed.After(h.Flaky[j].LastFailed)
	})
	return h
}
