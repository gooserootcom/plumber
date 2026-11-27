// Package notify delivers run notifications (Slack, generic webhooks, email).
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

// Message describes a finished run.
type Message struct {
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
}

// Title is a short summary line.
func (m Message) Title() string {
	verb := map[string]string{"success": "succeeded", "failed": "failed", "cancelled": "was cancelled"}[m.Status]
	if m.Status == "success" && m.Previous == "failed" {
		verb = "is fixed"
	}
	return fmt.Sprintf("%s #%d %s", m.Pipeline, m.Number, verb)
}

// ShouldSend evaluates `on:` conditions (default: failure, fixed).
func ShouldSend(on []string, status, previous string) bool {
	if len(on) == 0 {
		on = []string{"failure", "fixed"}
	}
	for _, c := range on {
		switch c {
		case "always":
			return true
		case "success":
			if status == "success" {
				return true
			}
		case "failure", "failed":
			if status == "failed" {
				return true
			}
		case "cancelled":
			if status == "cancelled" {
				return true
			}
		case "fixed":
			if status == "success" && previous == "failed" {
				return true
			}
		case "changed":
			if previous != "" && status != previous {
				return true
			}
		}
	}
	return false
}

var client = &http.Client{Timeout: 15 * time.Second}

// Slack posts to an incoming webhook using Block Kit.
func Slack(ctx context.Context, webhook string, m Message) error {
	emoji := map[string]string{"success": ":large_green_circle:", "failed": ":red_circle:", "cancelled": ":white_circle:"}[m.Status]
	short := m.Commit
	if len(short) > 8 {
		short = short[:8]
	}
	text := fmt.Sprintf("%s *<%s|%s>*\n`%s` %s · %s · %s", emoji, m.URL, m.Title(), short, firstLine(m.Message), m.Branch, m.Duration.Round(time.Second))
	if m.Error != "" {
		text += "\n> " + m.Error
	}
	body, _ := json.Marshal(map[string]any{
		"text":   m.Title(),
		"blocks": []any{map[string]any{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": text}}},
	})
	return post(ctx, webhook, body)
}

// Webhook posts the message as JSON.
func Webhook(ctx context.Context, url string, m Message) error {
	body, _ := json.Marshal(map[string]any{"event": "run.finished", "run": m})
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
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: [Plumber] %s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\n\nBranch: %s\nCommit: %s %s\nTrigger: %s by %s\nDuration: %s\n%s\n\n%s\n",
		from, strings.Join(to, ", "), m.Title(), m.Title(), m.Branch, m.Commit, firstLine(m.Message), m.Trigger, m.Actor,
		m.Duration.Round(time.Second), m.Error, m.URL)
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
