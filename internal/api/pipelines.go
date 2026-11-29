package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goosecicd/internal/auth"
	"goosecicd/internal/engine"
	"goosecicd/internal/pipeline"
	"goosecicd/internal/store"
)

type pipelineView struct {
	*store.Pipeline
	LastRun  *store.Run `json:"last_run"`
	Favorite bool       `json:"favorite"`
	Triggers []string   `json:"triggers"`
	Health   float64    `json:"health"` // success rate over recent runs (-1 = unknown)
}

func triggerList(sp *pipeline.Spec) []string {
	if sp == nil {
		return []string{}
	}
	var t []string
	if sp.On.Push != nil {
		t = append(t, "push")
	}
	if sp.On.PullRequest != nil {
		t = append(t, "pull_request")
	}
	if sp.On.Tag != nil {
		t = append(t, "tag")
	}
	if len(sp.On.Cron) > 0 {
		t = append(t, "cron")
	}
	if sp.On.Poll != "" {
		t = append(t, "poll")
	}
	if len(sp.On.Pipeline) > 0 {
		t = append(t, "upstream")
	}
	if sp.ManualAllowed() {
		t = append(t, "manual")
	}
	return t
}

func (s *Server) listPipelines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pls, err := s.S.ListPipelines(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	last, _ := s.S.LastRuns(ctx)
	favs, _ := s.S.Favorites(ctx, user(r).ID)
	since := time.Now().AddDate(0, 0, -30)
	out := make([]pipelineView, 0, len(pls))
	for _, p := range pls {
		p.Config, p.WebhookSecret = "", ""
		v := pipelineView{Pipeline: p, LastRun: last[p.ID], Favorite: favs[p.ID], Triggers: triggerList(s.E.Spec(p.ID)), Health: -1}
		if st, err := s.S.Stats(ctx, p.ID, since); err == nil && st.Total > 0 {
			v.Health = st.SuccessRate
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}

func (s *Server) getPipeline(w http.ResponseWriter, r *http.Request) {
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	favs, _ := s.S.Favorites(r.Context(), user(r).ID)
	last, _ := s.S.LastRuns(r.Context())
	if store.RoleRank(user(r).Role) < store.RoleRank(store.RoleMaintainer) {
		p.WebhookSecret = ""
	}
	writeJSON(w, 200, map[string]any{
		"pipeline": p, "favorite": favs[p.ID], "last_run": last[p.ID], "triggers": triggerList(s.E.Spec(p.ID)),
		"schedules": s.E.Schedules(r.Context(), p.ID),
		"webhook_url": fmt.Sprintf("%s/hooks/%d", s.E.ServerURL(), p.ID),
		"badge_url":   fmt.Sprintf("%s/badge/%s.svg", s.E.ServerURL(), p.Name),
	})
}

type pipelineInput struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Folder       string `json:"folder"`
	RepoURL      string `json:"repo_url"`
	Branch       string `json:"branch"`
	ConfigSource string `json:"config_source"`
	ConfigPath   string `json:"config_path"`
	Config       string `json:"config"`
	Credential   string `json:"credential"`
	Paused       bool   `json:"paused"`
}

func (in *pipelineInput) apply(p *store.Pipeline) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || strings.ContainsAny(in.Name, "/\\ ?#") {
		return fmt.Errorf("name is required and may not contain spaces, slashes, '?' or '#'")
	}
	if in.ConfigSource == "" {
		in.ConfigSource = "inline"
	}
	if in.ConfigSource != "inline" && in.ConfigSource != "repo" {
		return fmt.Errorf("config_source must be inline or repo")
	}
	if in.ConfigSource == "repo" && in.RepoURL == "" {
		return fmt.Errorf("a repository URL is required when the config lives in the repo")
	}
	if in.ConfigSource == "inline" {
		if _, err := pipeline.Parse([]byte(in.Config)); err != nil {
			return fmt.Errorf("invalid goose.yml: %v", err)
		}
	}
	if in.Branch == "" {
		in.Branch = "main"
	}
	if in.ConfigPath == "" {
		in.ConfigPath = ".plumber/plumber.yml"
	}
	p.Name, p.Description, p.Folder, p.RepoURL, p.Branch = in.Name, in.Description, strings.Trim(in.Folder, "/ "), strings.TrimSpace(in.RepoURL), in.Branch
	p.ConfigSource, p.ConfigPath, p.Config, p.Credential, p.Paused = in.ConfigSource, in.ConfigPath, in.Config, in.Credential, in.Paused
	return nil
}

func (s *Server) createPipeline(w http.ResponseWriter, r *http.Request) {
	var in pipelineInput
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	p := &store.Pipeline{WebhookSecret: auth.NewToken("")[:32]}
	if err := in.apply(p); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.S.CreatePipeline(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	go s.E.RefreshSpec(contextWithoutCancel(r), p)
	s.S.Audit(r.Context(), user(r).Username, "pipeline.create", p.Name, "")
	writeJSON(w, 201, p)
}

func (s *Server) updatePipeline(w http.ResponseWriter, r *http.Request) {
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in pipelineInput
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := in.apply(p); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.S.UpdatePipeline(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	refreshErr := ""
	if err := s.E.RefreshSpec(r.Context(), p); err != nil {
		refreshErr = err.Error()
	}
	s.S.Audit(r.Context(), user(r).Username, "pipeline.update", p.Name, "")
	writeJSON(w, 200, map[string]any{"pipeline": p, "spec_error": refreshErr})
}

func (s *Server) deletePipeline(w http.ResponseWriter, r *http.Request) {
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	runs, _ := s.S.ListRuns(r.Context(), store.RunFilter{PipelineID: p.ID, Limit: 500})
	for _, run := range runs {
		if !store.Terminal(run.Status) {
			_ = s.E.CancelRun(r.Context(), run.ID, user(r).Username)
		}
	}
	if err := s.S.DeletePipeline(r.Context(), p.ID); err != nil {
		s.fail(w, err)
		return
	}
	for _, run := range runs {
		_ = os.RemoveAll(s.E.ArtifactDir(run.ID))
	}
	s.E.ForgetPipeline(p.ID)
	s.S.Audit(r.Context(), user(r).Username, "pipeline.delete", p.Name, "")
	w.WriteHeader(204)
}

func (s *Server) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	p.WebhookSecret = auth.NewToken("")[:32]
	if err := s.S.UpdatePipeline(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "pipeline.webhook_secret", p.Name, "rotated")
	writeJSON(w, 200, map[string]string{"webhook_secret": p.WebhookSecret})
}

func (s *Server) favorite(w http.ResponseWriter, r *http.Request) {
	var in struct{ On bool }
	_ = decode(r, &in)
	if err := s.S.SetFavorite(r.Context(), user(r).ID, idParam(r, "id"), in.On); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

// pipelineSpec returns the parsed spec (params, jobs graph) for the run dialog.
func (s *Server) pipelineSpec(w http.ResponseWriter, r *http.Request) {
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	spec := s.E.Spec(p.ID)
	var loadErr string
	if spec == nil || r.URL.Query().Get("refresh") == "1" {
		sp, _, err := s.E.LoadSpec(r.Context(), p, r.URL.Query().Get("branch"), "")
		if err != nil {
			loadErr = err.Error()
		} else {
			spec = sp
		}
	}
	writeJSON(w, 200, map[string]any{"spec": spec, "error": loadErr, "graph": graphOf(spec)})
}

type graphNode struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Stage    string   `json:"stage"`
	Needs    []string `json:"needs"`
	Level    int      `json:"level"`
	Matrix   int      `json:"matrix"`
	Approval bool     `json:"approval"`
	If       string   `json:"if"`
	Image    string   `json:"image"`
	Steps    int      `json:"steps"`
}

func graphOf(spec *pipeline.Spec) []graphNode {
	if spec == nil {
		return []graphNode{}
	}
	level := map[string]int{}
	out := []graphNode{}
	for _, id := range spec.Order() {
		j := spec.Jobs[id]
		lv := 0
		for _, n := range j.Needs {
			if level[n]+1 > lv {
				lv = level[n] + 1
			}
		}
		level[id] = lv
		out = append(out, graphNode{ID: id, Name: firstNonEmpty(j.Name, id), Stage: j.Stage, Needs: nonNil([]string(j.Needs)), Level: lv,
			Matrix: len(pipeline.MatrixCombos(j.Matrix)), Approval: j.Approval != nil, If: j.If, Image: firstNonEmpty(j.Image, spec.Defaults.Image), Steps: len(j.Steps)})
	}
	return out
}

func (s *Server) validate(w http.ResponseWriter, r *http.Request) {
	var in struct{ Config string }
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	spec, err := pipeline.Parse([]byte(in.Config))
	if err != nil {
		problems := []string{err.Error()}
		if ve, ok := err.(*pipeline.ValidationError); ok {
			problems = ve.Problems
		}
		writeJSON(w, 200, map[string]any{"valid": false, "problems": problems, "graph": []graphNode{}})
		return
	}
	writeJSON(w, 200, map[string]any{"valid": true, "problems": []string{}, "graph": graphOf(spec), "triggers": triggerList(spec), "params": nonNil(spec.Params)})
}

// designerParse decodes goose.yml for the visual designer. A spec with validation
// problems is still returned (so it can be fixed visually); only unreadable YAML
// comes back as an error.
func (s *Server) designerParse(w http.ResponseWriter, r *http.Request) {
	var in struct{ Config string }
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	spec, order, problems, err := pipeline.Decode([]byte(in.Config))
	if err != nil {
		writeJSON(w, 200, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"spec": spec, "order": nonNil(order), "problems": nonNil(problems)})
}

// designerRender turns the designer's spec back into goose.yml.
func (s *Server) designerRender(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Spec  *pipeline.Spec
		Order []string
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if in.Spec == nil {
		in.Spec = &pipeline.Spec{}
	}
	y, err := pipeline.Render(in.Spec, in.Order)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"yaml": y})
}

func (s *Server) importJenkinsfile(w http.ResponseWriter, r *http.Request) {
	var in struct{ Jenkinsfile string }
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	y, warns, err := pipeline.ImportJenkinsfile(in.Jenkinsfile)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"yaml": y, "warnings": nonNil(warns)})
}

func (s *Server) runPipeline(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Branch string            `json:"branch"`
		Tag    string            `json:"tag"`
		Commit string            `json:"commit"`
		Params map[string]string `json:"params"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if sp := s.E.Spec(p.ID); sp != nil && !sp.ManualAllowed() {
		httpError(w, 400, "manual runs are disabled for this pipeline (on.manual: false)")
		return
	}
	trigger := "manual"
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		trigger = "api"
	}
	run, err := s.E.Trigger(r.Context(), engine.TriggerRequest{PipelineID: p.ID, Trigger: trigger, Actor: user(r).Username,
		Branch: in.Branch, Tag: in.Tag, Commit: in.Commit, Params: in.Params, Event: "manual"})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, run)
}

func (s *Server) pipelineRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.S.ListRuns(r.Context(), store.RunFilter{PipelineID: idParam(r, "id"), Limit: queryInt(r, "limit", 30),
		BeforeID: int64(queryInt(r, "before", 0)), Branch: r.URL.Query().Get("branch")})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(runs))
}

func (s *Server) pipelineStats(w http.ResponseWriter, r *http.Request) {
	id := idParam(r, "id")
	st, err := s.S.Stats(r.Context(), id, time.Now().AddDate(0, 0, -30))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, st)
}

// ---- runs ----

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	f := store.RunFilter{Limit: queryInt(r, "limit", 50), BeforeID: int64(queryInt(r, "before", 0)), Branch: r.URL.Query().Get("branch")}
	if st := r.URL.Query().Get("status"); st != "" {
		f.Status = strings.Split(st, ",")
	}
	runs, err := s.S.ListRuns(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(runs))
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.S.GetRun(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	jobs, err := s.S.RunJobs(r.Context(), run.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	arts, _ := s.S.RunArtifacts(r.Context(), run.ID)
	tests, _ := s.S.RunTests(r.Context(), run.ID)
	counts := map[string]int{"passed": 0, "failed": 0, "skipped": 0}
	for _, t := range tests {
		counts[t.Status]++
	}
	unmatched := s.E.UnmatchedQueued(r.Context())
	type jobView struct {
		*store.Job
		Pending string `json:"pending_reason,omitempty"`
		CanAppr bool   `json:"can_approve"`
	}
	jv := make([]jobView, 0, len(jobs))
	for _, j := range jobs {
		jv = append(jv, jobView{Job: j, Pending: unmatched[j.ID], CanAppr: j.Status == store.StatusWaiting && engine.CanApprove(j.Approvers, user(r))})
	}
	var graph []graphNode
	if sp, err := pipeline.Parse([]byte(run.Config)); err == nil {
		graph = graphOf(sp)
	}
	writeJSON(w, 200, map[string]any{"run": run, "jobs": jv, "artifacts": nonNil(arts), "tests": counts, "graph": nonNil(graph)})
}

func (s *Server) runTests(w http.ResponseWriter, r *http.Request) {
	t, err := s.S.RunTests(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(t))
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	if err := s.E.CancelRun(r.Context(), idParam(r, "id"), user(r).Username); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "run.cancel", fmt.Sprint(idParam(r, "id")), "")
	w.WriteHeader(204)
}

func (s *Server) rerun(w http.ResponseWriter, r *http.Request) {
	run, err := s.E.Rerun(r.Context(), idParam(r, "id"), user(r).Username)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, run)
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approve bool   `json:"approve"`
		Comment string `json:"comment"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.E.Approve(r.Context(), idParam(r, "id"), user(r), in.Approve, in.Comment); err != nil {
		httpError(w, 403, err.Error())
		return
	}
	s.S.Audit(r.Context(), user(r).Username, map[bool]string{true: "job.approve", false: "job.reject"}[in.Approve], fmt.Sprint(idParam(r, "id")), in.Comment)
	w.WriteHeader(204)
}

func (s *Server) jobLog(w http.ResponseWriter, r *http.Request) {
	id := idParam(r, "id")
	if _, err := s.S.GetJob(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	b, err := s.E.Logs.Read(id, int64(queryInt(r, "offset", 0)))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="job-%d.log"`, id))
	}
	w.Write(b)
}

// jobStream streams a job log over SSE: the backlog first, then live chunks.
func (s *Server) jobStream(w http.ResponseWriter, r *http.Request) {
	id := idParam(r, "id")
	if _, err := s.S.GetJob(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		httpError(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.E.Logs.Subscribe(id)
	defer cancel()
	send := func(event string, data []byte) {
		b, _ := json.Marshal(string(data))
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		fl.Flush()
	}
	backlog, _ := s.E.Logs.Read(id, int64(queryInt(r, "offset", 0)))
	if len(backlog) > 0 {
		send("log", backlog)
	}
	j, _ := s.S.GetJob(r.Context(), id)
	if j != nil && store.Terminal(j.Status) && !s.E.Logs.Live(id) {
		send("end", []byte(j.Status))
		return
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case data, ok := <-ch:
			if !ok {
				j, _ := s.S.GetJob(r.Context(), id)
				status := ""
				if j != nil {
					status = j.Status
				}
				send("end", []byte(status))
				return
			}
			send("log", data)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func (s *Server) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	a, err := s.S.GetArtifact(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	path := filepath.Join(s.E.ArtifactDir(a.RunID), fmt.Sprint(a.JobID), filepath.FromSlash(a.Path))
	if r.URL.Query().Get("inline") != "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filepath.Base(a.Path)))
	} else {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	http.ServeFile(w, r, path)
}

// events streams run/job status changes for live UI updates.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		httpError(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.E.Logs.Events()
	defer cancel()
	fmt.Fprint(w, ": connected\n\n")
	fl.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
