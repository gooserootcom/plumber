// Package notify delivers run notifications (Slack, Discord, Microsoft Teams,
// generic webhooks and email) for run events.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"
)

// Run lifecycle events a notification can subscribe to.
const (
	EventStarted   = "started"   // the run left the queue and began executing
	EventApproval  = "approval"  // a job is waiting at an approval gate
	EventSuccess   = "success"   // the run succeeded
	EventFailure   = "failure"   // the run failed
	EventFixed     = "fixed"     // the run succeeded after a failed run
	EventChanged   = "changed"   // the final status differs from the previous run's
	EventCancelled = "cancelled" // the run was cancelled
	EventAlways    = "always"    // every finished run
)

// Events lists every subscribable event, in display order.
var Events = []string{EventStarted, EventApproval, EventSuccess, EventFailure, EventFixed, EventChanged, EventCancelled, EventAlways}

// DefaultEvents apply when a notification lists none.
var DefaultEvents = []string{EventFailure, EventFixed}

// Message describes a run event.
type Message struct {
	Event    string        `json:"event"` // started | waiting | finished
	Pipeline string        `json:"pipeline"`
	Number   int64         `json:"number"`
	Status   string        `json:"status"`
	Previous string        `json:"previous_status"`
	Branch   string        `json:"branch"`
	Commit   string        `json:"commit"`
	Message  string        `json:"commit_message"`
	Trigger  string        `json:"trigger"`
	Actor    string        `json:"actor"`
	Duration time.Duration `json:"duration_seconds"`
	URL      string        `json:"url"`
	Error    string        `json:"error,omitempty"`
	Approval string        `json:"approval,omitempty"` // approval gate message (event "waiting")
	Job      string        `json:"job,omitempty"`      // job waiting for approval
}

// Title is a short summary line.
func (m Message) Title() string {
	switch m.Event {
	case "started":
		return fmt.Sprintf("%s #%d started", m.Pipeline, m.Number)
	case "waiting":
		if m.Job != "" {
			return fmt.Sprintf("%s #%d is waiting for approval (%s)", m.Pipeline, m.Number, m.Job)
		}
		return fmt.Sprintf("%s #%d is waiting for approval", m.Pipeline, m.Number)
	}
	verb := map[string]string{"success": "succeeded", "failed": "failed", "cancelled": "was cancelled"}[m.Status]
	if verb == "" {
		verb = m.Status
	}
	if m.Status == "success" && m.Previous == "failed" {
		verb = "is fixed"
	}
	return fmt.Sprintf("%s #%d %s", m.Pipeline, m.Number, verb)
}

// Fired returns the events a message represents, for matching against `on:` lists.
func (m Message) Fired() []string {
	switch m.Event {
	case "started":
		return []string{EventStarted}
	case "waiting":
		return []string{EventApproval}
	}
	out := []string{EventAlways}
	switch m.Status {
	case "success":
		out = append(out, EventSuccess)
		if m.Previous == "failed" {
			out = append(out, EventFixed)
		}
	case "failed":
		out = append(out, EventFailure)
	case "cancelled":
		out = append(out, EventCancelled)
	}
	if m.Previous != "" && m.Status != m.Previous && (m.Status == "success" || m.Status == "failed") {
		out = append(out, EventChanged)
	}
	return out
}

// Normalize maps aliases to canonical event names ("failed" → "failure", "waiting" → "approval").
func Normalize(ev string) string {
	switch ev = strings.ToLower(strings.TrimSpace(ev)); ev {
	case "failed", "fail":
		return EventFailure
	case "waiting", "approval_required", "approve":
		return EventApproval
	case "start", "running":
		return EventStarted
	case "succeeded", "passed":
		return EventSuccess
	case "canceled":
		return EventCancelled
	}
	return ev
}

// Valid reports whether ev (after Normalize) is a known event.
func Valid(ev string) bool {
	ev = Normalize(ev)
	for _, e := range Events {
		if e == ev {
			return true
		}
	}
	return false
}

// Matches reports whether a subscription to `on` (default: failure, fixed) covers m.
func Matches(on []string, m Message) bool {
	if len(on) == 0 {
		on = DefaultEvents
	}
	fired := m.Fired()
	for _, c := range on {
		c = Normalize(c)
		for _, f := range fired {
			if c == f {
				return true
			}
		}
	}
	return false
}

// ShouldSend evaluates `on:` conditions for a finished run (default: failure, fixed).
func ShouldSend(on []string, status, previous string) bool {
	return Matches(on, Message{Event: "finished", Status: status, Previous: previous})
}

var client = &http.Client{Timeout: 15 * time.Second}

// Channels that can deliver a message.
const (
	ChannelSlack   = "slack"
	ChannelDiscord = "discord"
	ChannelTeams   = "teams"
	ChannelWebhook = "webhook"
	ChannelEmail   = "email"
)

func (m Message) emoji() (slack, plain string) {
	switch {
	case m.Event == "started":
		return ":large_blue_circle:", "🔵"
	case m.Event == "waiting":
		return ":large_yellow_circle:", "🟡"
	case m.Status == "success":
		return ":large_green_circle:", "🟢"
	case m.Status == "failed":
		return ":red_circle:", "🔴"
	}
	return ":white_circle:", "⚪"
}

// details is the second line: commit, branch and (when finished) duration.
func (m Message) details(code string) string {
	short := m.Commit
	if len(short) > 8 {
		short = short[:8]
	}
	parts := []string{}
	if short != "" {
		parts = append(parts, code+short+code+" "+firstLine(m.Message))
	}
	if m.Branch != "" {
		parts = append(parts, m.Branch)
	}
	if m.Event == "finished" || m.Event == "" {
		parts = append(parts, m.Duration.Round(time.Second).String())
	} else if m.Actor != "" {
		parts = append(parts, m.Trigger+" by "+m.Actor)
	}
	return strings.Join(parts, " · ")
}

func (m Message) note() string {
	if m.Event == "waiting" {
		return m.Approval
	}
	return m.Error
}

// Slack posts to an incoming webhook using Block Kit.
func Slack(ctx context.Context, webhook string, m Message) error {
	e, _ := m.emoji()
	text := fmt.Sprintf("%s *<%s|%s>*\n%s", e, m.URL, m.Title(), m.details("`"))
	if n := m.note(); n != "" {
		text += "\n> " + n
	}
	body, _ := json.Marshal(map[string]any{
		"text":   m.Title(),
		"blocks": []any{map[string]any{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": text}}},
	})
	return post(ctx, webhook, body)
}

// Discord posts to a channel webhook.
func Discord(ctx context.Context, webhook string, m Message) error {
	_, e := m.emoji()
	text := fmt.Sprintf("%s **[%s](%s)**\n%s", e, m.Title(), m.URL, m.details("`"))
	if n := m.note(); n != "" {
		text += "\n> " + n
	}
	body, _ := json.Marshal(map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}})
	return post(ctx, webhook, body)
}

// Teams posts a MessageCard to a Microsoft Teams incoming webhook (or a Workflows URL that accepts it).
func Teams(ctx context.Context, webhook string, m Message) error {
	_, e := m.emoji()
	color := map[string]string{"success": "2EB67D", "failed": "E01E5A"}[m.Status]
	if m.Event == "waiting" {
		color = "ECB22E"
	}
	text := m.details("`")
	if n := m.note(); n != "" {
		text += "<br>" + n
	}
	body, _ := json.Marshal(map[string]any{
		"@type": "MessageCard", "@context": "https://schema.org/extensions", "summary": m.Title(), "themeColor": color,
		"title": e + " " + m.Title(), "text": text,
		"potentialAction": []any{map[string]any{"@type": "OpenUri", "name": "Open run", "targets": []any{map[string]string{"os": "default", "uri": m.URL}}}},
	})
	return post(ctx, webhook, body)
}

// Webhook posts the message as JSON: {"event": "run.<event>", "run": {...}}.
func Webhook(ctx context.Context, url string, m Message) error {
	ev := m.Event
	if ev == "" {
		ev = "finished"
	}
	body, _ := json.Marshal(map[string]any{"event": "run." + ev, "run": m})
	return post(ctx, url, body)
}

func post(ctx context.Context, url string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Plumber")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// SMTP holds mail settings.
type SMTP struct {
	Host, Port, User, Password, From string
}

// Email sends a plain-text notification.
func Email(cfg SMTP, to []string, m Message) error {
	if cfg.Host == "" || len(to) == 0 {
		return fmt.Errorf("smtp not configured")
	}
	port := cfg.Port
	if port == "" {
		port = "587"
	}
	from := cfg.From
	if from == "" {
		from = "goose-ci@localhost"
	}
	dur := ""
	if m.Event == "finished" || m.Event == "" {
		dur = "Duration: " + m.Duration.Round(time.Second).String() + "\n"
	}
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: [Plumber] %s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\n\nBranch: %s\nCommit: %s %s\nTrigger: %s by %s\n%s%s\n\n%s\n",
		from, strings.Join(to, ", "), m.Title(), m.Title(), m.Branch, m.Commit, firstLine(m.Message), m.Trigger, m.Actor,
		dur, m.note(), m.URL)
	var auth smtp.Auth
	if cfg.User != "" {
		auth = smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Host)
	}
	return smtp.SendMail(net.JoinHostPort(cfg.Host, port), auth, from, to, []byte(body))
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 90 {
		s = s[:87] + "..."
	}
	return s
}
