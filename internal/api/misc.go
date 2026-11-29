package api

import (
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"goosecicd/internal/auth"
	"goosecicd/internal/engine"
	"goosecicd/internal/scm"
	"goosecicd/internal/store"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	day, _ := s.S.Stats(ctx, 0, now.Add(-24*time.Hour))
	week, _ := s.S.Stats(ctx, 0, now.AddDate(0, 0, -7))
	perDay, _ := s.S.RunsPerDay(ctx, now.AddDate(0, 0, -13))
	active, _ := s.S.ActiveRuns(ctx)
	recent, _ := s.S.ListRuns(ctx, store.RunFilter{Limit: 12})
	agents, _ := s.S.ListAgents(ctx)
	queued, _ := s.S.QueuedJobs(ctx)
	waiting, _ := s.S.JobsByStatus(ctx, store.StatusWaiting)
	pls, _ := s.S.ListPipelines(ctx)
	last, _ := s.S.LastRuns(ctx)
	online, capacity, busy := 0, 0, 0
	for _, a := range agents {
		if a.Online && !a.Disabled {
			online++
			capacity += a.Capacity
			busy += a.Running
		}
	}
	var failing []*store.Run
	for _, p := range pls {
		if lr := last[p.ID]; lr != nil && lr.Status == store.StatusFailed {
			failing = append(failing, lr)
		}
	}
	type approval struct {
		*store.Job
		Run *store.Run `json:"run"`
	}
	var approvals []approval
	for _, j := range waiting {
		if run, err := s.S.GetRun(ctx, j.RunID); err == nil {
			run.Config = ""
			approvals = append(approvals, approval{Job: j, Run: run})
		}
	}
	// Fill missing days so the chart has a continuous axis.
	byDay := map[string]store.DayCount{}
	for _, d := range perDay {
		byDay[d.Day] = d
	}
	days := make([]store.DayCount, 0, 14)
	for i := 13; i >= 0; i-- {
		k := now.AddDate(0, 0, -i).UTC().Format("2006-01-02")
		d := byDay[k]
		d.Day = k
		days = append(days, d)
	}
	writeJSON(w, 200, map[string]any{
		"day": day, "week": week, "per_day": days, "active": nonNil(active), "recent": nonNil(recent),
		"agents": map[string]int{"total": len(agents), "online": online, "capacity": capacity, "busy": busy},
		"queue":  len(queued), "approvals": nonNil(approvals), "failing": nonNil(failing), "pipelines": len(pls),
	})
}

var settingKeys = []string{"server.url", "retention.runs", "smtp.host", "smtp.port", "smtp.user", "smtp.from", "ui.banner"}

func isStorageSetting(k string) bool {
	for _, x := range engine.StorageSettingKeys {
		if x == k {
			return true
		}
	}
	return false
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	for _, k := range settingKeys {
		out[k] = s.S.Setting(r.Context(), k)
	}
	for _, k := range engine.StorageSettingKeys {
		out[k] = s.S.Setting(r.Context(), k)
	}
	out["smtp.password_set"] = s.S.Setting(r.Context(), "smtp.password") != ""
	out["server.url_effective"] = s.E.ServerURL()
	writeJSON(w, 200, out)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	allowed := map[string]bool{}
	for _, k := range settingKeys {
		allowed[k] = true
	}
	for k, v := range in {
		switch {
		case k == "smtp.password":
			if v != "" {
				enc, _ := s.E.Box.Seal(v)
				_ = s.S.SetSetting(r.Context(), k, enc)
			}
		case isStorageSetting(k):
			if v = strings.TrimSpace(v); v != "" {
				if f, err := strconv.ParseFloat(v, 64); err != nil || f < 0 {
					httpError(w, 400, k+" must be a non-negative number")
					return
				}
			}
			_ = s.S.SetSetting(r.Context(), k, v)
		case k == "retention.runs":
			if n, err := strconv.Atoi(v); err != nil || n < 0 {
				httpError(w, 400, "retention.runs must be a non-negative number")
				return
			}
			_ = s.S.SetSetting(r.Context(), k, v)
		case allowed[k]:
			_ = s.S.SetSetting(r.Context(), k, strings.TrimSpace(v))
		}
	}
	s.S.Audit(r.Context(), user(r).Username, "settings.update", "", "")
	s.getSettings(w, r)
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request) {
	a, err := s.S.ListAudit(r.Context(), queryInt(r, "limit", 200))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(a))
}

// metrics exposes Prometheus text-format gauges.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	agents, _ := s.S.ListAgents(ctx)
	queued, _ := s.S.QueuedJobs(ctx)
	running, _ := s.S.JobsByStatus(ctx, store.StatusRunning)
	day, _ := s.S.Stats(ctx, 0, time.Now().Add(-24*time.Hour))
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	online := 0
	for _, a := range agents {
		if a.Online {
			online++
		}
		fmt.Fprintf(w, "goose_agent_running_jobs{agent=%q} %d\n", a.Name, a.Running)
	}
	fmt.Fprintf(w, "goose_agents_online %d\ngoose_jobs_queued %d\ngoose_jobs_running %d\n", online, len(queued), len(running))
	fmt.Fprintf(w, "goose_runs_24h_total %d\ngoose_runs_24h_failed %d\ngoose_runs_24h_success_ratio %.4f\ngoose_runs_24h_avg_duration_seconds %.1f\n",
		day.Total, day.Failed, day.SuccessRate, day.AvgSeconds)
}

// badge renders an SVG status badge for a pipeline (public).
func (s *Server) badge(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	p, err := s.S.PipelineByName(r.Context(), name)
	status, color := "unknown", "#9f9f9f"
	if err == nil {
		f := store.RunFilter{PipelineID: p.ID, Limit: 1, Status: []string{store.StatusSuccess, store.StatusFailed}}
		if b := r.URL.Query().Get("branch"); b != "" {
			f.Branch = b
		}
		if runs, err := s.S.ListRuns(r.Context(), f); err == nil && len(runs) > 0 {
			status = map[string]string{store.StatusSuccess: "passing", store.StatusFailed: "failing"}[runs[0].Status]
			color = map[string]string{"passing": "#0e7a4e", "failing": "#c2183a"}[status]
		}
	}
	label := "goose ci"
	lw, sw := 8+len(label)*7, 10+len(status)*7
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache, max-age=0")
	fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s">
<linearGradient id="g" x2="0" y2="100%%"><stop offset="0" stop-color="#fff" stop-opacity=".12"/><stop offset="1" stop-opacity=".12"/></linearGradient>
<clipPath id="c"><rect width="%d" height="20" rx="4"/></clipPath>
<g clip-path="url(#c)"><rect width="%d" height="20" fill="#5c0012"/><rect x="%d" width="%d" height="20" fill="%s"/><rect width="%d" height="20" fill="url(#g)"/></g>
<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,sans-serif" font-size="11">
<text x="%d" y="14">%s</text><text x="%d" y="14">%s</text></g></svg>`,
		lw+sw, label, status, lw+sw, lw, lw, sw, color, lw+sw, lw/2, label, lw+sw/2, status)
}

// webhook receives SCM events for one pipeline.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.S.GetPipeline(ctx, idParam(r, "id"))
	if err != nil {
		httpError(w, 404, "unknown pipeline")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		httpError(w, 400, "cannot read body")
		return
	}
	provider := scm.DetectProvider(r.Header)
	if !verifyWebhook(provider, r, body, p.WebhookSecret) {
		httpError(w, 401, "invalid webhook signature or token")
		return
	}
	ev, err := scm.ParseWebhook(provider, r.Header, body)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	if ev.Kind == "ping" {
		writeJSON(w, 200, map[string]string{"result": "pong"})
		return
	}
	if p.Paused {
		writeJSON(w, 200, map[string]string{"result": "ignored", "reason": "pipeline paused"})
		return
	}
	if ev.Deleted {
		writeJSON(w, 200, map[string]string{"result": "ignored", "reason": "ref deleted"})
		return
	}
	if strings.Contains(strings.ToLower(ev.Message), "[skip ci]") || strings.Contains(strings.ToLower(ev.Message), "[ci skip]") {
		writeJSON(w, 200, map[string]string{"result": "ignored", "reason": "[skip ci]"})
		return
	}
	// Generic hooks (provider "generic") always trigger; SCM events honour `on:` filters.
	if provider != "generic" {
		if spec := s.E.Spec(p.ID); spec != nil {
			if ok, why := engine.MatchesEvent(spec, ev); !ok {
				writeJSON(w, 200, map[string]string{"result": "ignored", "reason": why})
				return
			}
		}
	}
	params := map[string]string{}
	for k, v := range r.URL.Query() {
		if k != "token" && len(v) > 0 {
			params[k] = v[0]
		}
	}
	trigger := ev.Kind
	if provider == "generic" {
		trigger = "webhook"
	}
	run, err := s.E.Trigger(ctx, engine.TriggerRequest{PipelineID: p.ID, Trigger: trigger, Actor: firstNonEmpty(ev.Actor, provider),
		Branch: ev.Branch, Tag: ev.Tag, Commit: ev.SHA, Message: ev.Message, Event: ev.Kind, Files: ev.Files, PRNumber: ev.PRNumber, Params: params})
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"result": "triggered", "run_id": run.ID, "number": run.Number})
}

func verifyWebhook(provider string, r *http.Request, body []byte, secret string) bool {
	if secret == "" {
		return false
	}
	eq := func(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
	switch provider {
	case "github":
		if sig := r.Header.Get("X-Hub-Signature-256"); sig != "" {
			return auth.VerifyHMAC(secret, body, sig)
		}
	case "gitea":
		if sig := firstNonEmpty(r.Header.Get("X-Gitea-Signature"), r.Header.Get("X-Gogs-Signature")); sig != "" {
			return auth.VerifyHMAC(secret, body, sig)
		}
	case "gitlab":
		return eq(r.Header.Get("X-Gitlab-Token"), secret)
	case "bitbucket":
		if sig := r.Header.Get("X-Hub-Signature"); sig != "" {
			return auth.VerifyHMAC(secret, body, sig)
		}
	}
	// Fallback for every provider: shared token in header or query string.
	return eq(firstNonEmpty(r.Header.Get("X-Goose-Token"), r.URL.Query().Get("token")), secret)
}
