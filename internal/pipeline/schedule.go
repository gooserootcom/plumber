package pipeline

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // timezones work even on hosts without zoneinfo (scratch/alpine images)

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

// CronParser parses schedules: 5-field cron plus descriptors (@daily, @every 1h).
var CronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// CronEntry is one schedule under on.cron. It is written either as a bare
// expression ("0 2 * * *") or as a mapping with options.
type CronEntry struct {
	Schedule string            `yaml:"schedule" json:"schedule"`
	Timezone string            `yaml:"timezone,omitempty" json:"timezone,omitempty"` // IANA name, e.g. Europe/Berlin
	Branch   string            `yaml:"branch,omitempty" json:"branch,omitempty"`     // default: the pipeline's branch
	Params   map[string]string `yaml:"params,omitempty" json:"params,omitempty"`
	CatchUp  bool              `yaml:"catch_up,omitempty" json:"catch_up,omitempty"` // run once after downtime missed a slot
}

// simple reports whether the entry is only an expression (written back as a string).
func (c CronEntry) simple() bool {
	return c.Timezone == "" && c.Branch == "" && len(c.Params) == 0 && !c.CatchUp
}

// Expr returns the expression handed to the scheduler, with the timezone
// (the entry's own, else defaultTZ) as a CRON_TZ prefix.
func (c CronEntry) Expr(defaultTZ string) string {
	tz := firstNonEmptyStr(c.Timezone, defaultTZ)
	s := strings.TrimSpace(c.Schedule)
	if tz == "" || strings.HasPrefix(s, "CRON_TZ=") || strings.HasPrefix(s, "TZ=") || strings.HasPrefix(s, "@every") {
		return s
	}
	return "CRON_TZ=" + tz + " " + s
}

// Next returns the next n fire times after from.
func (c CronEntry) Next(defaultTZ string, from time.Time, n int) ([]time.Time, error) {
	sched, err := CronParser.Parse(c.Expr(defaultTZ))
	if err != nil {
		return nil, err
	}
	out := make([]time.Time, 0, n)
	t := from
	for i := 0; i < n; i++ {
		t = sched.Next(t)
		if t.IsZero() {
			break
		}
		out = append(out, t)
	}
	return out, nil
}

var cronKeys = map[string]bool{"schedule": true, "timezone": true, "branch": true, "params": true, "catch_up": true}

// CronList accepts a single expression, or a list of expressions and mappings.
type CronList []CronEntry

func (l *CronList) UnmarshalYAML(n *yaml.Node) error {
	items := []*yaml.Node{n}
	if n.Kind == yaml.SequenceNode {
		items = n.Content
	}
	var out CronList
	for _, it := range items {
		switch it.Kind {
		case yaml.ScalarNode:
			if strings.TrimSpace(it.Value) != "" {
				out = append(out, CronEntry{Schedule: it.Value})
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(it.Content); i += 2 {
				if k := it.Content[i]; !cronKeys[k.Value] {
					return fmt.Errorf("line %d: field %s not found in a cron entry (schedule, timezone, branch, params, catch_up)", k.Line, k.Value)
				}
			}
			type raw CronEntry
			var r raw
			if err := it.Decode(&r); err != nil {
				return err
			}
			out = append(out, CronEntry(r))
		default:
			return fmt.Errorf("line %d: a cron entry must be an expression or a mapping", it.Line)
		}
	}
	*l = out
	return nil
}

// MarshalYAML writes plain expressions as strings so files stay tidy.
func (c CronEntry) MarshalYAML() (any, error) {
	if c.simple() {
		return c.Schedule, nil
	}
	type raw CronEntry
	return raw(c), nil
}

// MarshalJSON mirrors MarshalYAML (the designer edits the JSON form).
func (c CronEntry) MarshalJSON() ([]byte, error) {
	if c.simple() {
		return json.Marshal(c.Schedule)
	}
	type raw CronEntry
	return json.Marshal(raw(c))
}

func (c *CronEntry) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*c = CronEntry{Schedule: s}
		return nil
	}
	type raw CronEntry
	var r raw
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	*c = CronEntry(r)
	return nil
}

// PollExpr turns on.poll into a scheduler expression. It accepts an interval
// ("5m", "1h") or a cron expression.
func PollExpr(poll string) (string, error) {
	poll = strings.TrimSpace(poll)
	if d, err := time.ParseDuration(poll); err == nil {
		if d < time.Minute {
			return "", fmt.Errorf("poll interval %s is too short (minimum 1m)", poll)
		}
		return "@every " + d.String(), nil
	}
	if _, err := CronParser.Parse(poll); err != nil {
		return "", fmt.Errorf("poll %q is neither an interval (5m) nor a cron expression: %v", poll, err)
	}
	return poll, nil
}

// validateSchedules checks on.cron, on.timezone and on.poll.
func (t *Triggers) validateSchedules() []string {
	var p []string
	if t.Timezone != "" {
		if _, err := time.LoadLocation(t.Timezone); err != nil {
			p = append(p, fmt.Sprintf("on.timezone %q is not a known timezone (use an IANA name such as Europe/Berlin)", t.Timezone))
		}
	}
	for i, c := range t.Cron {
		where := fmt.Sprintf("on.cron[%d]", i)
		if strings.TrimSpace(c.Schedule) == "" {
			p = append(p, where+": schedule is required")
			continue
		}
		if c.Timezone != "" {
			if _, err := time.LoadLocation(c.Timezone); err != nil {
				p = append(p, fmt.Sprintf("%s: timezone %q is not a known timezone (use an IANA name such as Europe/Berlin)", where, c.Timezone))
				continue
			}
		}
		if _, err := CronParser.Parse(c.Expr(t.Timezone)); err != nil {
			p = append(p, fmt.Sprintf("%s: invalid schedule %q: %v", where, c.Schedule, err))
		}
	}
	if t.Poll != "" {
		if _, err := PollExpr(t.Poll); err != nil {
			p = append(p, "on.poll: "+err.Error())
		}
	}
	return p
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
