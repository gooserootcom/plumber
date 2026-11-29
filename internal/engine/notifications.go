package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"goosecicd/internal/notify"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

// notifyRulesKey holds the server-wide notification rules (JSON, sealed with the master key
// because targets are usually secret webhook URLs).
const notifyRulesKey = "notify.rules"

// Run events passed to dispatch.
const (
	evStarted  = "started"
	evWaiting  = "waiting"
	evFinished = "finished"
)

// NotificationRules returns the server-wide notification rules.
func (e *Engine) NotificationRules(ctx context.Context) ([]notify.Rule, error) {
	raw := e.Store.Setting(ctx, notifyRulesKey)
	if raw == "" {
		return []notify.Rule{}, nil
	}
	plain, err := e.Box.Open(raw)
	if err != nil {
		return nil, fmt.Errorf("decrypt notification rules: %w", err)
	}
	var rules []notify.Rule
	if err := json.Unmarshal([]byte(plain), &rules); err != nil {
		return nil, fmt.Errorf("decode notification rules: %w", err)
	}
	if rules == nil {
		rules = []notify.Rule{}
	}
	return rules, nil
}

// SaveNotificationRules validates and stores the rules, returning the cleaned list.
func (e *Engine) SaveNotificationRules(ctx context.Context, rules []notify.Rule) ([]notify.Rule, error) {
	ids := map[string]bool{}
	for i := range rules {
		if err := rules[i].Clean(); err != nil {
			return nil, err
		}
		if ids[rules[i].ID] {
			rules[i].ID = ""
			_ = rules[i].Clean() // assign a fresh id to duplicates
		}
		ids[rules[i].ID] = true
	}
	if rules == nil {
		rules = []notify.Rule{}
	}
	b, _ := json.Marshal(rules)
	enc, err := e.Box.Seal(string(b))
	if err != nil {
		return nil, err
	}
	return rules, e.Store.SetSetting(ctx, notifyRulesKey, enc)
}

// TestNotification sends a sample "failed" message through one rule.
func (e *Engine) TestNotification(ctx context.Context, r notify.Rule) error {
	if err := r.Clean(); err != nil {
		return err
	}
	msg := notify.Message{Event: evFinished, Pipeline: "example-pipeline", Number: 42, Status: store.StatusFailed, Previous: store.StatusSuccess,
		Branch: "main", Commit: "0123456789abcdef", Message: "Test notification from Plumber", Trigger: "manual", Actor: "plumber",
		Duration: 83 * time.Second, Error: "This is a test message: your notification channel works.", URL: e.ServerURL() + "/settings/notifications"}
	sec, _ := e.Secrets(ctx, 0)
	vars, _ := e.Store.VariablesFor(ctx, 0)
	target, err := e.notifyTarget(r.Target, &pipeline.Context{Vars: map[string]any{"secrets": sec, "vars": vars}})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return notify.Send(ctx, r.Channel, target, e.smtpConfig(ctx), msg)
}

func (e *Engine) notifyTarget(t string, c *pipeline.Context) (string, error) {
	out, err := pipeline.Interpolate(t, c)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("target is empty (is the secret defined?)")
	}
	return out, nil
}

func (e *Engine) smtpConfig(ctx context.Context) notify.SMTP {
	s, _ := e.Store.Settings(ctx, "smtp.")
	pass := s["smtp.password"]
	if pass != "" {
		pass, _ = e.Box.Open(pass)
	}
	return notify.SMTP{Host: s["smtp.host"], Port: s["smtp.port"], User: s["smtp.user"], Password: pass, From: s["smtp.from"]}
}

// dispatch sends notifications for a run event to the pipeline's `notify:` entries
// and to every matching server-wide rule. It is best effort: failures are logged
// and recorded in the audit log.
func (e *Engine) dispatch(ctx context.Context, runID int64, event string) {
	r, err := e.Store.GetRun(ctx, runID)
	if err != nil {
		return
	}
	var spec *pipeline.Spec
	if s, err := pipeline.Parse([]byte(r.Config)); err == nil {
		spec = s
	}
	rules, err := e.NotificationRules(ctx)
	if err != nil {
		e.Log.Warn("notification rules", "err", err)
	}
	if (spec == nil || len(spec.Notify) == 0) && len(rules) == 0 {
		return
	}

	msg := notify.Message{Event: event, Pipeline: r.PipelineName, Number: r.Number, Status: r.Status, Branch: r.Branch,
		Commit: r.CommitSHA, Message: r.CommitMessage, Trigger: r.Trigger, Actor: r.Actor, Error: r.Error,
		URL: fmt.Sprintf("%s/runs/%d", e.ServerURL(), r.ID)}
	switch event {
	case evFinished:
		if older, err := e.Store.ListRuns(ctx, store.RunFilter{PipelineID: r.PipelineID, BeforeID: r.ID, Status: []string{store.StatusSuccess, store.StatusFailed}, Limit: 1}); err == nil && len(older) > 0 {
			msg.Previous = older[0].Status
		}
		if r.StartedAt.Valid && r.FinishedAt.Valid {
			msg.Duration = r.FinishedAt.Time.Sub(r.StartedAt.Time)
		}
	case evWaiting:
		msg.Error = ""
		if jobs, err := e.Store.RunJobs(ctx, r.ID); err == nil {
			for _, j := range jobs {
				if j.Status == store.StatusWaiting {
					msg.Job, msg.Approval = j.Name, j.ApprovalMessage
					break
				}
			}
		}
	default: // started: the run may already sit at a gate; report it as running
		msg.Error, msg.Status = "", store.StatusRunning
	}

	var (
		sec    map[string]string
		vars   map[string]string
		loaded bool
	)
	ectx := func() *pipeline.Context {
		if !loaded {
			sec, _ = e.Secrets(ctx, r.PipelineID)
			vars, _ = e.Store.VariablesFor(ctx, r.PipelineID)
			loaded = true
		}
		return &pipeline.Context{Vars: map[string]any{"secrets": sec, "vars": vars, "params": r.Params, "branch": r.Branch}}
	}
	send := func(source, channel, target string) {
		t, err := e.notifyTarget(target, ectx())
		if err == nil {
			sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err = notify.Send(sctx, channel, t, e.smtpConfig(ctx), msg)
			cancel()
		}
		if err != nil {
			e.Log.Warn("notification failed", "run", r.ID, "event", event, "via", source, "err", err)
			e.Store.Audit(ctx, "system", "notify.failed", fmt.Sprintf("%s #%d", r.PipelineName, r.Number), fmt.Sprintf("%s (%s): %v", source, channel, err))
		}
	}

	if spec != nil {
		for i, n := range spec.Notify {
			if !notify.Matches(n.On, msg) {
				continue
			}
			src := fmt.Sprintf("pipeline notify[%d]", i)
			switch {
			case n.Slack != "":
				send(src, notify.ChannelSlack, n.Slack)
			case n.Discord != "":
				send(src, notify.ChannelDiscord, n.Discord)
			case n.Teams != "":
				send(src, notify.ChannelTeams, n.Teams)
			case n.Webhook != "":
				send(src, notify.ChannelWebhook, n.Webhook)
			case len(n.Email) > 0:
				send(src, notify.ChannelEmail, strings.Join(n.Email, ","))
			}
		}
	}
	for _, rule := range rules {
		if !rule.Enabled || !notify.Matches(rule.Events, msg) {
			continue
		}
		if len(rule.Pipelines) > 0 && !pipeline.MatchAny(rule.Pipelines, r.PipelineName) {
			continue
		}
		if len(rule.Branches) > 0 && !pipeline.MatchAny(rule.Branches, r.Branch) {
			continue
		}
		send("rule "+rule.Name, rule.Channel, rule.Target)
	}
}
