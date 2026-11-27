package api

import (
	"fmt"
	"net/http"

	"goosecicd/internal/notify"
)

// listNotifications returns the server-wide notification rules and the events they can use.
func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	rules, err := s.E.NotificationRules(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"rules":          rules,
		"events":         notify.Events,
		"default_events": notify.DefaultEvents,
		"smtp_ready":     s.S.Setting(r.Context(), "smtp.host") != "",
	})
}

// putNotifications replaces the full rule list.
func (s *Server) putNotifications(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Rules []notify.Rule `json:"rules"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	rules, err := s.E.SaveNotificationRules(r.Context(), in.Rules)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "notifications.update", "", fmt.Sprintf("%d rule(s)", len(rules)))
	s.listNotifications(w, r)
}

// testNotification sends a sample message through one (possibly unsaved) rule.
func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) {
	var rule notify.Rule
	if err := decode(r, &rule); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.E.TestNotification(r.Context(), rule); err != nil {
		httpError(w, 400, "test failed: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
