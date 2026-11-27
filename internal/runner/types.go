// Package runner executes Plumber jobs on an agent (built-in or remote).
package runner

import (
	"context"
	"io"

	"goosecicd/internal/jenkins"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

// Assignment is everything an agent needs to run one job. It is produced by the
// engine when a job is leased and travels over the agent protocol as JSON.
type Assignment struct {
	JobID      int64  `json:"job_id"`
	RunID      int64  `json:"run_id"`
	RunNumber  int64  `json:"run_number"`
	PipelineID int64  `json:"pipeline_id"`
	Pipeline   string `json:"pipeline"`
	Key        string `json:"key"`
	Attempt    int    `json:"attempt"`

	Repo      Repo                 `json:"repo"`
	Job       pipeline.Job         `json:"job"`
	Defaults  pipeline.JobDefaults `json:"defaults"`
	Env       map[string]string    `json:"env"`  // pipeline-level env
	Vars      map[string]any       `json:"vars"` // expression context (params, branch, needs…)
	Secrets   map[string]string    `json:"secrets"`
	Plugins   map[string]string    `json:"plugins"` // name -> manifest YAML
	Jenkins   *jenkins.Config      `json:"jenkins,omitempty"`
	ServerURL string               `json:"server_url"`
	// Quarantined lists tests ("suite::name") whose failures must not fail the job.
	Quarantined []string `json:"quarantined,omitempty"`
}

// Repo identifies the source to check out.
type Repo struct {
	URL        string `json:"url"`
	Branch     string `json:"branch"`
	Tag        string `json:"tag"`
	Commit     string `json:"commit"`
	Credential string `json:"credential"`           // token or SSH private key (plaintext)
	LocalPath  string `json:"local_path,omitempty"` // copy this directory instead of cloning (goose run)
}

// Result is the outcome reported when a job finishes.
type Result struct {
	Status  string            `json:"status"` // success | failed | cancelled
	Error   string            `json:"error"`
	Outputs map[string]string `json:"outputs"`
}

// Reporter is how a runner reports progress. The built-in agent implements it
// in-process; remote agents implement it over HTTP.
type Reporter interface {
	Log(ctx context.Context, jobID int64, data []byte) error
	Steps(ctx context.Context, jobID int64, steps []store.StepState) error
	Artifact(ctx context.Context, jobID int64, path string, r io.Reader, size int64) error
	Tests(ctx context.Context, jobID int64, cases []store.TestCase) error
	// Heartbeat extends the lease; cancelled=true means the user cancelled the job.
	Heartbeat(ctx context.Context, jobID int64) (cancelled bool, err error)
	Complete(ctx context.Context, jobID int64, res Result) error
}
