// Package pipeline defines the goose.yml pipeline format: parsing, validation,
// matrix expansion, DAG ordering, expressions and Jenkinsfile import.
package pipeline

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Spec is a parsed goose.yml.
type Spec struct {
	Name     string            `yaml:"name,omitempty" json:"name"`
	On       Triggers          `yaml:"on,omitempty" json:"on"`
	Params   []Param           `yaml:"params,omitempty" json:"params,omitempty"`
	Env      map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	Defaults JobDefaults       `yaml:"defaults,omitempty" json:"defaults"`
	Jobs     map[string]*Job   `yaml:"jobs" json:"jobs"`
	Notify   []Notify          `yaml:"notify,omitempty" json:"notify,omitempty"`
	// CommitStatus reports run status back to the Git host (on by default when possible).
	CommitStatus *CommitStatus `yaml:"commit_status,omitempty" json:"commit_status,omitempty"`
	// Concurrency: max simultaneous runs of this pipeline (0 = unlimited).
	Concurrency int `yaml:"concurrency,omitempty" json:"concurrency,omitempty"`
	// CancelPrevious cancels older in-flight runs on the same branch.
	CancelPrevious bool `yaml:"cancel_previous,omitempty" json:"cancel_previous,omitempty"`

	order []string
}

// Triggers declares what starts a run.
type Triggers struct {
	Push        *RefFilter    `yaml:"push,omitempty" json:"push,omitempty"`
	PullRequest *RefFilter    `yaml:"pull_request,omitempty" json:"pull_request,omitempty"`
	Tag         *RefFilter    `yaml:"tag,omitempty" json:"tag,omitempty"`
	Cron        CronList      `yaml:"cron,omitempty" json:"cron,omitempty"`
	Timezone    string        `yaml:"timezone,omitempty" json:"timezone,omitempty"` // default timezone for cron entries
	Poll        string        `yaml:"poll,omitempty" json:"poll,omitempty"`         // interval (5m) or cron expression
	Manual      *bool         `yaml:"manual,omitempty" json:"manual,omitempty"`
	Pipeline    []UpstreamRef `yaml:"pipeline,omitempty" json:"pipeline,omitempty"`
}

// RefFilter limits a trigger to branches / paths (glob patterns, "!" negates).
type RefFilter struct {
	Branches StringList `yaml:"branches,omitempty" json:"branches,omitempty"`
	Paths    StringList `yaml:"paths,omitempty" json:"paths,omitempty"`
}

// UpstreamRef triggers this pipeline when another finishes.
type UpstreamRef struct {
	Name   string     `yaml:"name,omitempty" json:"name"`
	Status StringList `yaml:"status,omitempty" json:"status,omitempty"` // success (default), failure, any
}

// Param is a run parameter (like Jenkins "build with parameters").
type Param struct {
	Name        string   `yaml:"name,omitempty" json:"name"`
	Type        string   `yaml:"type,omitempty" json:"type"` // string | bool | choice (alias: select) | text | secret
	Default     string   `yaml:"default,omitempty" json:"default,omitempty"`
	Options     []string `yaml:"options,omitempty" json:"options,omitempty"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	Required    bool     `yaml:"required,omitempty" json:"required,omitempty"`
}

// JobDefaults apply to every job unless overridden.
type JobDefaults struct {
	Image   string     `yaml:"image,omitempty" json:"image,omitempty"`
	RunsOn  StringList `yaml:"runs_on,omitempty" json:"runs_on,omitempty"`
	Timeout Duration   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Retry   int        `yaml:"retry,omitempty" json:"retry,omitempty"`
	Shell   string     `yaml:"shell,omitempty" json:"shell,omitempty"`
}

// Job is a unit of work scheduled on one agent.
type Job struct {
	Name      string              `yaml:"name,omitempty" json:"name,omitempty"`
	Stage     string              `yaml:"stage,omitempty" json:"stage,omitempty"`
	Needs     StringList          `yaml:"needs,omitempty" json:"needs,omitempty"`
	If        string              `yaml:"if,omitempty" json:"if,omitempty"`
	Image     string              `yaml:"image,omitempty" json:"image,omitempty"`
	RunsOn    StringList          `yaml:"runs_on,omitempty" json:"runs_on,omitempty"`
	Env       map[string]string   `yaml:"env,omitempty" json:"env,omitempty"`
	Matrix    map[string][]string `yaml:"matrix,omitempty" json:"matrix,omitempty"`
	Services  []Service           `yaml:"services,omitempty" json:"services,omitempty"`
	Steps     []Step              `yaml:"steps" json:"steps"`
	Timeout   Duration            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Retry     int                 `yaml:"retry,omitempty" json:"retry,omitempty"`
	Approval  *Approval           `yaml:"approval,omitempty" json:"approval,omitempty"`
	Artifacts StringList          `yaml:"artifacts,omitempty" json:"artifacts,omitempty"`
	Tests     StringList          `yaml:"tests,omitempty" json:"tests,omitempty"` // JUnit XML report globs
	Cache     *Cache              `yaml:"cache,omitempty" json:"cache,omitempty"`
	Checkout  *bool               `yaml:"checkout,omitempty" json:"checkout,omitempty"`
	AllowFail bool                `yaml:"allow_failure,omitempty" json:"allow_failure,omitempty"`
	Shell     string              `yaml:"shell,omitempty" json:"shell,omitempty"`
	WorkDir   string              `yaml:"workdir,omitempty" json:"workdir,omitempty"`
}

// Service is a sidecar container (database, cache…) reachable by its alias.
type Service struct {
	Image string            `yaml:"image,omitempty" json:"image"`
	Alias string            `yaml:"alias,omitempty" json:"alias,omitempty"`
	Env   map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

// Approval pauses a job until a user approves it.
type Approval struct {
	Message   string     `yaml:"message,omitempty" json:"message,omitempty"`
	Approvers StringList `yaml:"approvers,omitempty" json:"approvers,omitempty"` // usernames or roles
	Timeout   Duration   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// Cache restores and saves paths keyed by a template (e.g. "npm-${{ hashFiles('package-lock.json') }}").
type Cache struct {
	Key   string     `yaml:"key,omitempty" json:"key"`
	Paths StringList `yaml:"paths,omitempty" json:"paths"`
}

// Step is either a shell command (run) or a plugin invocation (uses).
type Step struct {
	Name            string            `yaml:"name,omitempty" json:"name,omitempty"`
	Run             string            `yaml:"run,omitempty" json:"run,omitempty"`
	Uses            string            `yaml:"uses,omitempty" json:"uses,omitempty"`
	With            map[string]any    `yaml:"with,omitempty" json:"with,omitempty"`
	Env             map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	If              string            `yaml:"if,omitempty" json:"if,omitempty"`
	ContinueOnError bool              `yaml:"continue_on_error,omitempty" json:"continue_on_error,omitempty"`
	Retry           int               `yaml:"retry,omitempty" json:"retry,omitempty"`
	Timeout         Duration          `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	WorkDir         string            `yaml:"workdir,omitempty" json:"workdir,omitempty"`
	// Parallel makes this step a group whose child steps run at the same time
	// in the same workspace. env and workdir on the group apply to every child.
	Parallel []Step `yaml:"parallel,omitempty" json:"parallel,omitempty"`
	// FailFast (groups only) cancels the other children as soon as one fails.
	FailFast bool `yaml:"fail_fast,omitempty" json:"fail_fast,omitempty"`
}

// IsGroup reports whether the step is a parallel group.
func (s Step) IsGroup() bool { return len(s.Parallel) > 0 }

// UnmarshalYAML lets a step be written as a bare string ("- npm test").
func (s *Step) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		s.Run = n.Value
		return nil
	}
	type raw Step
	return n.Decode((*raw)(s))
}

// Label is a human readable step name.
func (s Step) Label() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Uses != "" {
		return s.Uses
	}
	if s.IsGroup() {
		names := make([]string, len(s.Parallel))
		for i, c := range s.Parallel {
			names[i] = c.Label()
		}
		l := "Parallel: " + strings.Join(names, ", ")
		if len(l) > 60 {
			l = l[:57] + "..."
		}
		return l
	}
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(s.Run), "\n", 2)[0])
	if len(line) > 60 {
		line = line[:57] + "..."
	}
	return line
}

// Notify sends a message on run events.
type Notify struct {
	Slack   string     `yaml:"slack,omitempty" json:"slack,omitempty"`     // webhook URL (may be ${{ secrets.X }})
	Discord string     `yaml:"discord,omitempty" json:"discord,omitempty"` // Discord channel webhook URL
	Teams   string     `yaml:"teams,omitempty" json:"teams,omitempty"`     // Microsoft Teams incoming webhook URL
	Webhook string     `yaml:"webhook,omitempty" json:"webhook,omitempty"` // generic JSON POST
	Email   StringList `yaml:"email,omitempty" json:"email,omitempty"`
	// On lists events: started, approval, success, failure, fixed, changed, cancelled, always
	// (default: failure, fixed).
	On StringList `yaml:"on,omitempty" json:"on,omitempty"`
}

// CommitStatus configures status reporting to the Git host (GitHub, GitLab, Gitea, Bitbucket),
// so pull requests show the result and the check can be made required.
// `commit_status: false` turns it off; a mapping overrides the defaults.
type CommitStatus struct {
	Disabled bool   `yaml:"-" json:"disabled,omitempty"`
	Context  string `yaml:"context,omitempty" json:"context,omitempty"`   // check name (default "plumber/<pipeline>")
	Token    string `yaml:"token,omitempty" json:"token,omitempty"`       // API token (default: the pipeline's git credential)
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty"` // github | gitlab | gitea | bitbucket (default: from repo URL)
	APIURL   string `yaml:"api_url,omitempty" json:"api_url,omitempty"`   // API base for self-hosted instances
}

// UnmarshalYAML accepts `true`, `false` or a mapping.
func (c *CommitStatus) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var on bool
		if err := n.Decode(&on); err != nil {
			return fmt.Errorf("line %d: commit_status must be true, false or a mapping", n.Line)
		}
		*c = CommitStatus{Disabled: !on}
		return nil
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			switch k := n.Content[i]; k.Value {
			case "context", "token", "provider", "api_url":
			default:
				return fmt.Errorf("line %d: field %s not found in commit_status (context, token, provider, api_url)", k.Line, k.Value)
			}
		}
	}
	type raw CommitStatus
	var r raw
	if err := n.Decode(&r); err != nil {
		return err
	}
	*c = CommitStatus(r)
	return nil
}

// MarshalYAML writes `false` for a disabled block so it round-trips.
func (c CommitStatus) MarshalYAML() (any, error) {
	if c.Disabled {
		return false, nil
	}
	type raw CommitStatus
	return raw(c), nil
}

// Enabled reports whether status reporting is on (default true).
func (c *CommitStatus) Enabled() bool { return c == nil || !c.Disabled }

// StringList accepts a scalar or a sequence.
type StringList []string

func (l *StringList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if n.Value == "" {
			*l = nil
			return nil
		}
		*l = []string{n.Value}
		return nil
	}
	var v []string
	if err := n.Decode(&v); err != nil {
		return err
	}
	*l = v
	return nil
}

// Duration parses "30m", "1h30m" or plain seconds.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v := strings.TrimSpace(n.Value)
	if v == "" {
		return nil
	}
	if dur, err := time.ParseDuration(v); err == nil {
		*d = Duration(dur)
		return nil
	}
	var secs int
	if _, err := fmt.Sscanf(v, "%d", &secs); err == nil {
		*d = Duration(time.Duration(secs) * time.Second)
		return nil
	}
	return fmt.Errorf("invalid duration %q", v)
}

// MarshalYAML writes durations as "1h30m0s" so they round-trip.
func (d Duration) MarshalYAML() (any, error) {
	if d == 0 {
		return "", nil
	}
	return d.String(), nil
}

// String formats like "1h30m" or "10m" (no trailing zero units).
func (d Duration) String() string {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (d Duration) MarshalJSON() ([]byte, error) {
	if d == 0 {
		return []byte(`""`), nil
	}
	return []byte(`"` + d.String() + `"`), nil
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" {
		*d = 0
		return nil
	}
	dur, err := time.ParseDuration(s)
	*d = Duration(dur)
	return err
}

// D returns the time.Duration value.
func (d Duration) D() time.Duration { return time.Duration(d) }

// ValidationError lists every problem found in a spec.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string { return strings.Join(e.Problems, "; ") }

// Parse decodes and validates goose.yml content.
func Parse(src []byte) (*Spec, error) {
	var s Spec
	dec := yaml.NewDecoder(strings.NewReader(string(src)))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, &ValidationError{Problems: []string{cleanYAMLErr(err)}}
	}
	s.normalizeParams()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// normalizeParams rewrites "select", an accepted spelling of the choice type.
func (s *Spec) normalizeParams() {
	for i := range s.Params {
		if s.Params[i].Type == "select" {
			s.Params[i].Type = "choice"
		}
	}
}

func cleanYAMLErr(err error) string {
	return strings.TrimPrefix(err.Error(), "yaml: ")
}

// Validate checks structure, references and cycles.
func (s *Spec) Validate() error {
	var p []string
	if len(s.Jobs) == 0 {
		p = append(p, "at least one job is required under 'jobs'")
	}
	for id, j := range s.Jobs {
		if j == nil {
			p = append(p, fmt.Sprintf("job %q is empty", id))
			continue
		}
		if !validID(id) {
			p = append(p, fmt.Sprintf("job id %q must contain only letters, digits, '-' or '_'", id))
		}
		if len(j.Steps) == 0 {
			p = append(p, fmt.Sprintf("job %q has no steps", id))
		}
		for _, n := range j.Needs {
			if _, ok := s.Jobs[n]; !ok {
				p = append(p, fmt.Sprintf("job %q needs unknown job %q", id, n))
			}
			if n == id {
				p = append(p, fmt.Sprintf("job %q cannot need itself", id))
			}
		}
		for i, st := range j.Steps {
			p = append(p, validateStep(st, fmt.Sprintf("job %q step %d", id, i+1), true)...)
		}
		if j.If != "" {
			if _, err := ParseExpr(j.If); err != nil {
				p = append(p, fmt.Sprintf("job %q: invalid if: %v", id, err))
			}
		}
		for k, vals := range j.Matrix {
			if len(vals) == 0 {
				p = append(p, fmt.Sprintf("job %q matrix axis %q is empty", id, k))
			}
		}
		for _, svc := range j.Services {
			if svc.Image == "" {
				p = append(p, fmt.Sprintf("job %q has a service without an image", id))
			}
		}
	}
	seen := map[string]bool{}
	for _, prm := range s.Params {
		if prm.Name == "" {
			p = append(p, "parameter without a name")
		}
		if seen[prm.Name] {
			p = append(p, fmt.Sprintf("duplicate parameter %q", prm.Name))
		}
		seen[prm.Name] = true
		switch prm.Type {
		case "", "string", "bool", "choice", "text", "secret":
		default:
			p = append(p, fmt.Sprintf("parameter %q has unknown type %q", prm.Name, prm.Type))
		}
		if prm.Type == "choice" && len(prm.Options) == 0 {
			p = append(p, fmt.Sprintf("select (choice) parameter %q needs options", prm.Name))
		}
	}
	p = append(p, s.On.validateSchedules()...)
	if cs := s.CommitStatus; cs != nil && cs.Provider != "" {
		switch cs.Provider {
		case "github", "gitlab", "gitea", "bitbucket":
		default:
			p = append(p, fmt.Sprintf("commit_status.provider %q must be github, gitlab, gitea or bitbucket", cs.Provider))
		}
	}
	if len(p) == 0 {
		order, err := topo(s.Jobs)
		if err != nil {
			p = append(p, err.Error())
		}
		s.order = order
	}
	if len(p) > 0 {
		sort.Strings(p)
		return &ValidationError{Problems: p}
	}
	return nil
}

// validateStep checks one step; groups are allowed only at the top level of a job.
func validateStep(st Step, where string, topLevel bool) []string {
	var p []string
	if st.If != "" {
		if _, err := ParseExpr(st.If); err != nil {
			p = append(p, fmt.Sprintf("%s: invalid if: %v", where, err))
		}
	}
	if st.IsGroup() {
		if !topLevel {
			return append(p, fmt.Sprintf("%s: parallel groups cannot be nested", where))
		}
		if st.Run != "" || st.Uses != "" || len(st.With) > 0 || st.Retry != 0 || st.Timeout != 0 {
			p = append(p, fmt.Sprintf("%s: a parallel group cannot have run, uses, with, retry or timeout (set them on its steps)", where))
		}
		for k, c := range st.Parallel {
			p = append(p, validateStep(c, fmt.Sprintf("%s parallel step %d", where, k+1), false)...)
		}
		return p
	}
	if st.FailFast {
		p = append(p, fmt.Sprintf("%s: fail_fast only applies to a parallel group", where))
	}
	if st.Run == "" && st.Uses == "" {
		p = append(p, fmt.Sprintf("%s needs 'run' or 'uses'", where))
	}
	if st.Run != "" && st.Uses != "" {
		p = append(p, fmt.Sprintf("%s cannot have both 'run' and 'uses'", where))
	}
	return p
}

func validID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// Order returns job ids in a stable topological order.
func (s *Spec) Order() []string {
	if s.order == nil {
		s.order, _ = topo(s.Jobs)
	}
	return s.order
}

func topo(jobs map[string]*Job) ([]string, error) {
	ids := make([]string, 0, len(jobs))
	for id := range jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	state := map[string]int{} // 0 new, 1 visiting, 2 done
	var out []string
	var visit func(id string, path []string) error
	visit = func(id string, path []string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("dependency cycle: %s", strings.Join(append(path, id), " -> "))
		case 2:
			return nil
		}
		state[id] = 1
		needs := append([]string(nil), jobs[id].Needs...)
		sort.Strings(needs)
		for _, n := range needs {
			if _, ok := jobs[n]; !ok {
				continue
			}
			if err := visit(n, append(path, id)); err != nil {
				return err
			}
		}
		state[id] = 2
		out = append(out, id)
		return nil
	}
	for _, id := range ids {
		if err := visit(id, nil); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ManualAllowed reports whether manual runs are permitted (default true).
func (s *Spec) ManualAllowed() bool { return s.On.Manual == nil || *s.On.Manual }

// MatrixCombos expands a matrix into ordered combinations.
func MatrixCombos(m map[string][]string) []map[string]string {
	if len(m) == 0 {
		return []map[string]string{nil}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	combos := []map[string]string{{}}
	for _, k := range keys {
		var next []map[string]string
		for _, c := range combos {
			for _, v := range m[k] {
				n := map[string]string{}
				for ck, cv := range c {
					n[ck] = cv
				}
				n[k] = v
				next = append(next, n)
			}
		}
		combos = next
	}
	return combos
}

// ComboLabel renders a matrix combination like "node=20, os=linux".
func ComboLabel(c map[string]string) string {
	if len(c) == 0 {
		return ""
	}
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + c[k]
	}
	return strings.Join(parts, ", ")
}
