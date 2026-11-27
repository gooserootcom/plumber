package notify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
)

// Rule is a server-wide notification configured in Settings → Notifications.
// It sends run events from any matching pipeline to one channel.
type Rule struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Enabled   bool     `json:"enabled"`
	Channel   string   `json:"channel"`   // slack | discord | teams | webhook | email
	Target    string   `json:"target"`    // webhook URL, or comma-separated email addresses; may use ${{ secrets.X }}
	Events    []string `json:"events"`    // see Events (default: failure, fixed)
	Pipelines []string `json:"pipelines"` // pipeline names or globs; empty = all
	Branches  []string `json:"branches"`  // branch globs; empty = all
}

// Recipients splits an email target into addresses.
func (r Rule) Recipients() []string {
	var out []string
	for _, a := range strings.FieldsFunc(r.Target, func(c rune) bool { return c == ',' || c == ';' || c == ' ' || c == '\n' }) {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// Clean normalises a rule and reports the first problem with it.
func (r *Rule) Clean() error {
	r.Name = strings.TrimSpace(r.Name)
	r.Channel = strings.ToLower(strings.TrimSpace(r.Channel))
	r.Target = strings.TrimSpace(r.Target)
	if r.ID == "" {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		r.ID = hex.EncodeToString(b)
	}
	if r.Name == "" {
		return fmt.Errorf("name is required")
	}
	switch r.Channel {
	case ChannelSlack, ChannelDiscord, ChannelTeams, ChannelWebhook:
		if r.Target == "" {
			return fmt.Errorf("%s: webhook URL is required", r.Name)
		}
		if !strings.Contains(r.Target, "${{") {
			if u, err := url.Parse(r.Target); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("%s: webhook URL must be an http(s) URL or a ${{ secrets.NAME }} reference", r.Name)
			}
		}
	case ChannelEmail:
		to := r.Recipients()
		if len(to) == 0 {
			return fmt.Errorf("%s: at least one email address is required", r.Name)
		}
		for _, a := range to {
			if _, err := mail.ParseAddress(a); err != nil {
				return fmt.Errorf("%s: invalid email address %q", r.Name, a)
			}
		}
		r.Target = strings.Join(to, ", ")
	default:
		return fmt.Errorf("%s: unknown channel %q (slack, discord, teams, webhook, email)", r.Name, r.Channel)
	}
	seen := map[string]bool{}
	events := []string{}
	for _, e := range r.Events {
		if !Valid(e) {
			return fmt.Errorf("%s: unknown event %q", r.Name, e)
		}
		if e = Normalize(e); !seen[e] {
			seen[e] = true
			events = append(events, e)
		}
	}
	if len(events) == 0 {
		events = append(events, DefaultEvents...)
	}
	r.Events = events
	r.Pipelines = trimList(r.Pipelines)
	r.Branches = trimList(r.Branches)
	return nil
}

func trimList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Send delivers m through a channel. target is an interpolated URL or address list.
func Send(ctx context.Context, channel, target string, smtpCfg SMTP, m Message) error {
	switch channel {
	case ChannelSlack:
		return Slack(ctx, target, m)
	case ChannelDiscord:
		return Discord(ctx, target, m)
	case ChannelTeams:
		return Teams(ctx, target, m)
	case ChannelWebhook:
		return Webhook(ctx, target, m)
	case ChannelEmail:
		return Email(smtpCfg, Rule{Target: target}.Recipients(), m)
	}
	return fmt.Errorf("unknown channel %q", channel)
}
