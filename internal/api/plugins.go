package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"goosecicd/internal/auth"
	"goosecicd/internal/jenkins"
	"goosecicd/internal/plugins"
	"goosecicd/internal/store"
)

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) {
	scope := int64(-1)
	if v := r.URL.Query().Get("pipeline_id"); v != "" {
		scope = int64(queryInt(r, "pipeline_id", 0))
	}
	list, err := s.S.ListSecrets(r.Context(), scope)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(list))
}

func (s *Server) putSecret(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string `json:"name"`
		Value       string `json:"value"`
		Provider    string `json:"provider"` // "" = encrypted locally; vault|aws|gcp = external reference
		Ref         string `json:"ref"`
		PipelineID  int64  `json:"pipeline_id"`
		Description string `json:"description"`
		SkipVerify  bool   `json:"skip_verify"` // save an external reference without fetching it
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if !secretName.MatchString(in.Name) {
		httpError(w, 400, "secret names must look like ENV variables (letters, digits, underscore)")
		return
	}
	existing, err := s.S.FindSecret(r.Context(), in.Name, in.PipelineID)
	if err != nil && err != store.ErrNotFound {
		s.fail(w, err)
		return
	}
	found := err == nil
	sec := &store.Secret{Name: in.Name, PipelineID: in.PipelineID, Description: in.Description, UpdatedBy: user(r).Username}
	if in.Provider != "" {
		in.Ref = strings.TrimSpace(in.Ref)
		if s.E.Ext == nil || !s.E.Ext.Has(in.Provider) {
			httpError(w, 400, "unknown secret provider "+in.Provider+" (use vault, aws or gcp)")
			return
		}
		if in.Ref == "" {
			httpError(w, 400, "a reference is required for an external secret")
			return
		}
		if in.Value != "" {
			httpError(w, 400, "external secrets take a reference, not a value")
			return
		}
		if !in.SkipVerify {
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			_, err := s.E.Ext.ResolveFresh(ctx, in.Provider, in.Ref)
			cancel()
			if err != nil {
				httpError(w, 400, "could not read the secret: "+err.Error())
				return
			}
		}
		sec.Provider, sec.Ref = in.Provider, in.Ref
	} else {
		if in.Value == "" && (!found || existing.Provider != "") {
			httpError(w, 400, "value is required for a new secret")
			return
		}
		if in.Value != "" {
			if sec.ValueEnc, err = s.E.Box.Seal(in.Value); err != nil {
				s.fail(w, err)
				return
			}
		}
	}
	if err := s.S.PutSecret(r.Context(), sec); err != nil {
		s.fail(w, err)
		return
	}
	detail := scopeLabel(in.PipelineID)
	if sec.Provider != "" {
		detail += ", " + sec.Provider + ":" + sec.Ref
	}
	s.S.Audit(r.Context(), user(r).Username, "secret.put", in.Name, detail)
	writeJSON(w, 200, sec)
}

// secretProviders lists the external secret managers and whether the server
// has credentials configured for them.
func (s *Server) secretProviders(w http.ResponseWriter, r *http.Request) {
	if s.E.Ext == nil {
		writeJSON(w, 200, []any{})
		return
	}
	writeJSON(w, 200, s.E.Ext.Providers())
}

func scopeLabel(id int64) string {
	if id == 0 {
		return "global"
	}
	return "pipeline " + itoa(id)
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	sec, err := s.S.GetSecret(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.S.DeleteSecret(r.Context(), sec.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "secret.delete", sec.Name, scopeLabel(sec.PipelineID))
	w.WriteHeader(204)
}

// ---- native plugins ----

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.S.ListPlugins(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	type custom struct {
		*store.Plugin
		Info  *plugins.Info `json:"info"`
		Error string        `json:"error,omitempty"`
	}
	cs := make([]custom, 0, len(list))
	for _, p := range list {
		c := custom{Plugin: p}
		if m, err := plugins.ParseManifest(p.Manifest); err == nil {
			info := m.Info()
			c.Info = &info
		} else {
			c.Error = err.Error()
		}
		cs = append(cs, c)
	}
	writeJSON(w, 200, map[string]any{"builtin": plugins.Builtins, "custom": cs})
}

func (s *Server) putPlugin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Manifest string `json:"manifest"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	m, err := plugins.ParseManifest(in.Manifest)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	p := &store.Plugin{Name: m.Name, Description: m.Description, Manifest: in.Manifest, Enabled: in.Enabled == nil || *in.Enabled}
	if err := s.S.PutPlugin(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "plugin.put", m.Name, "")
	writeJSON(w, 200, p)
}

func (s *Server) deletePlugin(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if err := s.S.DeletePlugin(r.Context(), name); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "plugin.delete", name, "")
	w.WriteHeader(204)
}

// ---- Jenkins bridge ----

func (s *Server) jenkinsClient(ctx context.Context) (*jenkins.Client, error) {
	cfg := s.E.JenkinsConfig(ctx)
	if cfg == nil {
		return nil, errBridgeOff
	}
	return jenkins.New(*cfg), nil
}

type apiErr string

func (e apiErr) Error() string { return string(e) }

const errBridgeOff = apiErr("the Jenkins bridge is disabled; enable it under Plugins → Jenkins bridge")

func (s *Server) jenkinsStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	set, _ := s.S.Settings(ctx, "jenkins.")
	mode := set["jenkins.mode"]
	if mode == "" {
		mode = "disabled"
	}
	out := map[string]any{
		"mode": mode, "url": set["jenkins.url"], "user": set["jenkins.user"], "path_map": set["jenkins.path_map"],
		"node": set["jenkins.node"], "port": set["jenkins.port"], "image": set["jenkins.image"], "has_token": set["jenkins.token"] != "",
		"plugins": set["jenkins.plugins"],
	}
	if mode == "managed" {
		m := s.E.ManagedJenkins(ctx)
		out["container"] = m.Status(ctx)
		out["url"] = m.URL()
	}
	if c, err := s.jenkinsClient(ctx); err == nil {
		pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		info, err := c.Ping(pctx)
		cancel()
		if err != nil {
			out["reachable"] = false
			out["error"] = err.Error()
		} else {
			out["reachable"] = true
			out["info"] = info
			if pending, restart, err := c.UpdateJobs(ctx); err == nil {
				out["pending_installs"] = pending
				out["restart_required"] = restart
			}
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) jenkinsConfigure(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode    string `json:"mode"`
		URL     string `json:"url"`
		User    string `json:"user"`
		Token   string `json:"token"`
		PathMap string `json:"path_map"`
		Node    string `json:"node"`
		Port    string `json:"port"`
		Image   string `json:"image"`
		Plugins string `json:"plugins"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	ctx := r.Context()
	switch in.Mode {
	case "disabled", "managed", "external":
	default:
		httpError(w, 400, "mode must be disabled, managed or external")
		return
	}
	set := func(k, v string) { _ = s.S.SetSetting(ctx, "jenkins."+k, v) }
	set("mode", in.Mode)
	set("url", strings.TrimRight(in.URL, "/"))
	set("user", in.User)
	set("path_map", in.PathMap)
	set("node", in.Node)
	set("port", in.Port)
	set("image", in.Image)
	set("plugins", in.Plugins)
	if in.Token != "" {
		enc, _ := s.E.Box.Seal(in.Token)
		set("token", enc)
	} else if in.Mode == "managed" && s.S.Setting(ctx, "jenkins.token") == "" {
		enc, _ := s.E.Box.Seal(auth.NewToken("")[:24])
		set("token", enc)
	}
	s.S.Audit(ctx, user(r).Username, "jenkins.configure", in.Mode, in.URL)
	s.jenkinsStatus(w, r)
}

func (s *Server) jenkinsManaged(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.S.Setting(ctx, "jenkins.mode") != "managed" {
		httpError(w, 400, "switch the bridge to managed mode first")
		return
	}
	m := s.E.ManagedJenkins(ctx)
	var err error
	switch chi.URLParam(r, "action") {
	case "start":
		err = m.Start(ctx)
		if err == nil {
			// Wait for readiness in the background; the UI polls status.
			go func() {
				bctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer cancel()
				if werr := m.WaitReady(bctx, 10*time.Minute); werr != nil {
					s.Log.Warn("managed jenkins", "err", werr)
				}
			}()
		}
	case "stop":
		err = m.Stop(ctx)
	case "recreate":
		_ = m.Remove(ctx)
		err = m.Start(ctx)
	default:
		httpError(w, 404, "unknown action")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(ctx, user(r).Username, "jenkins.managed", chi.URLParam(r, "action"), "")
	writeJSON(w, 200, map[string]string{"container": m.Status(ctx)})
}

func (s *Server) jenkinsManagedLogs(w http.ResponseWriter, r *http.Request) {
	m := s.E.ManagedJenkins(r.Context())
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(m.Logs(r.Context(), queryInt(r, "lines", 200))))
}

func (s *Server) jenkinsPlugins(w http.ResponseWriter, r *http.Request) {
	c, err := s.jenkinsClient(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	pl, err := c.Plugins(r.Context())
	if err != nil {
		httpError(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, nonNil(pl))
}

func (s *Server) jenkinsCatalog(w http.ResponseWriter, r *http.Request) {
	res, total, err := s.E.Catalog.Search(r.Context(), r.URL.Query().Get("q"), queryInt(r, "limit", 60))
	if err != nil {
		httpError(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"plugins": nonNil(res), "total": total})
}

func (s *Server) jenkinsInstall(w http.ResponseWriter, r *http.Request) {
	var in struct{ Names []string }
	if err := decode(r, &in); err != nil || len(in.Names) == 0 {
		httpError(w, 400, "names is required")
		return
	}
	c, err := s.jenkinsClient(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := c.InstallPlugins(r.Context(), in.Names); err != nil {
		httpError(w, 502, err.Error())
		return
	}
	// Remember managed plugins so a recreated container gets them back.
	if s.S.Setting(r.Context(), "jenkins.mode") == "managed" {
		cur := s.S.Setting(r.Context(), "jenkins.plugins")
		have := map[string]bool{}
		var list []string
		for _, p := range strings.Split(cur, ",") {
			if p = strings.TrimSpace(p); p != "" && !have[p] {
				have[p] = true
				list = append(list, p)
			}
		}
		for _, n := range in.Names {
			name, _, _ := strings.Cut(n, "@")
			if !have[name] {
				have[name] = true
				list = append(list, name)
			}
		}
		_ = s.S.SetSetting(r.Context(), "jenkins.plugins", strings.Join(list, ","))
	}
	s.S.Audit(r.Context(), user(r).Username, "jenkins.install", strings.Join(in.Names, ","), "")
	writeJSON(w, 202, map[string]any{"queued": in.Names})
}

func (s *Server) jenkinsUninstall(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := decode(r, &in); err != nil || in.Name == "" {
		httpError(w, 400, "name is required")
		return
	}
	c, err := s.jenkinsClient(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := c.UninstallPlugin(r.Context(), in.Name); err != nil {
		httpError(w, 502, err.Error())
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "jenkins.uninstall", in.Name, "")
	w.WriteHeader(204)
}

func (s *Server) jenkinsRestart(w http.ResponseWriter, r *http.Request) {
	c, err := s.jenkinsClient(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := c.SafeRestart(r.Context()); err != nil {
		httpError(w, 502, err.Error())
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "jenkins.restart", "", "")
	w.WriteHeader(202)
}
