// Package api exposes the Plumber REST API, live streams, webhooks and the web UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"goosecicd/internal/auth"
	"goosecicd/internal/engine"
	"goosecicd/internal/store"
)

// Server holds API dependencies.
type Server struct {
	E       *engine.Engine
	S       *store.Store
	Log     *slog.Logger
	Version string
	UI      fs.FS // built web UI (may be nil in dev)

	router http.Handler // set by Handler; MCP tools call REST routes through it
}

type ctxKey int

const userKey ctxKey = 1

const sessionCookie = "goose_session"

// Handler builds the HTTP router.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP, middleware.Recoverer, s.logRequests)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	r.Get("/badge/{name}.svg", s.badge)
	r.Post("/hooks/{id}", s.webhook)

	// Model Context Protocol endpoint for AI assistants (see mcp.go).
	r.With(middleware.NoCache, mcpBearer, s.authenticate).Post("/mcp", s.mcp)
	r.Get("/mcp", mcpMethodNotAllowed)
	r.Delete("/mcp", mcpMethodNotAllowed)

	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.NoCache)
		r.Get("/setup", s.setupStatus)
		r.Post("/setup", s.setup)
		r.Post("/auth/login", s.login)
		r.Post("/auth/logout", s.logout)

		// Agent protocol (agent tokens, not user auth).
		r.Post("/agent/register", s.agentRegister)
		r.Group(func(r chi.Router) {
			r.Use(s.agentAuth)
			r.Post("/agent/lease", s.agentLease)
			r.Post("/agent/heartbeat", s.agentPing)
			r.Post("/agent/jobs/{id}/log", s.agentLog)
			r.Put("/agent/jobs/{id}/steps", s.agentSteps)
			r.Post("/agent/jobs/{id}/artifacts", s.agentArtifact)
			r.Post("/agent/jobs/{id}/tests", s.agentTests)
			r.Post("/agent/jobs/{id}/heartbeat", s.agentJobHeartbeat)
			r.Post("/agent/jobs/{id}/complete", s.agentComplete)
		})

		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)
			r.Get("/auth/me", s.me)
			r.Put("/auth/me", s.updateMe)
			r.Get("/auth/me/appearance", s.getAppearance)
			r.Put("/auth/me/appearance", s.putAppearance)
			r.Get("/tokens", s.listTokens)
			r.Post("/tokens", s.createToken)
			r.Delete("/tokens/{id}", s.deleteToken)

			r.Get("/dashboard", s.dashboard)
			r.Get("/events", s.events)
			r.Get("/metrics", s.metrics)

			r.Get("/pipelines", s.listPipelines)
			r.Get("/pipelines/{id}", s.getPipeline)
			r.Get("/pipelines/{id}/spec", s.pipelineSpec)
			r.Get("/pipelines/{id}/runs", s.pipelineRuns)
			r.Get("/pipelines/{id}/stats", s.pipelineStats)
			r.Get("/pipelines/{id}/test-health", s.testHealth)
			r.Post("/pipelines/{id}/favorite", s.favorite)
			r.Post("/validate", s.validate)
			r.Post("/import/jenkinsfile", s.importJenkinsfile)
			r.Post("/designer/parse", s.designerParse)
			r.Post("/designer/render", s.designerRender)

			r.Get("/runs", s.listRuns)
			r.Get("/runs/{id}", s.getRun)
			r.Get("/runs/{id}/tests", s.runTests)
			r.Get("/jobs/{id}/log", s.jobLog)
			r.Get("/jobs/{id}/stream", s.jobStream)
			r.Get("/artifacts/{id}", s.downloadArtifact)

			r.Get("/plugins", s.listPlugins)
			r.Get("/examples", s.listExamples)
			r.Get("/docs", s.getDocs)
			r.Get("/agents", s.listAgents)

			r.Group(func(r chi.Router) {
				r.Use(s.require(store.RoleDeveloper))
				r.Post("/pipelines/{id}/run", s.runPipeline)
				r.Post("/runs/{id}/cancel", s.cancelRun)
				r.Post("/runs/{id}/rerun", s.rerun)
				r.Post("/jobs/{id}/approve", s.approve)
			})
			r.Group(func(r chi.Router) {
				r.Use(s.require(store.RoleMaintainer))
				r.Post("/pipelines", s.createPipeline)
				r.Put("/pipelines/{id}", s.updatePipeline)
				r.Delete("/pipelines/{id}", s.deletePipeline)
				r.Post("/pipelines/{id}/webhook-secret", s.rotateWebhookSecret)
				r.Post("/pipelines/{id}/quarantine", s.quarantineTest)
				r.Delete("/pipelines/{id}/quarantine", s.releaseTest)
				r.Get("/secrets", s.listSecrets)
				r.Get("/secrets/providers", s.secretProviders)
				r.Post("/secrets", s.putSecret)
				r.Delete("/secrets/{id}", s.deleteSecret)
				r.Get("/variables", s.listVariables)
				r.Post("/variables", s.putVariable)
				r.Delete("/variables/{id}", s.deleteVariable)
				r.Post("/plugins", s.putPlugin)
				r.Delete("/plugins/{name}", s.deletePlugin)
				r.Get("/jenkins", s.jenkinsStatus)
				r.Get("/jenkins/plugins", s.jenkinsPlugins)
				r.Get("/jenkins/catalog", s.jenkinsCatalog)
				r.Post("/jenkins/plugins/install", s.jenkinsInstall)
				r.Post("/jenkins/plugins/uninstall", s.jenkinsUninstall)
				r.Post("/jenkins/restart", s.jenkinsRestart)
			})
			r.Group(func(r chi.Router) {
				r.Use(s.require(store.RoleAdmin))
				r.Get("/users", s.listUsers)
				r.Post("/users", s.createUser)
				r.Put("/users/{id}", s.updateUser)
				r.Delete("/users/{id}", s.deleteUser)
				r.Get("/settings", s.getSettings)
				r.Put("/settings", s.putSettings)
				r.Get("/audit", s.audit)
				r.Get("/storage", s.getStorage)
				r.Post("/storage/clean", s.cleanStorage)
				r.Get("/notifications", s.listNotifications)
				r.Put("/notifications", s.putNotifications)
				r.Post("/notifications/test", s.testNotification)
				r.Put("/agents/{id}", s.updateAgent)
				r.Delete("/agents/{id}", s.deleteAgent)
				r.Post("/agents/token", s.rotateAgentToken)
				r.Put("/jenkins", s.jenkinsConfigure)
				r.Post("/jenkins/managed/{action}", s.jenkinsManaged)
				r.Get("/jenkins/managed/logs", s.jenkinsManagedLogs)
			})
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpError(w, http.StatusNotFound, "no such endpoint") })
	})

	if s.UI != nil {
		r.Handle("/*", spaHandler(s.UI))
	}
	s.router = r
	return r
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		if strings.HasPrefix(r.URL.Path, "/api/agent/") && ww.Status() < 400 {
			return // agents are chatty
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || ww.Status() >= 500 {
			s.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "dur", time.Since(start).Round(time.Millisecond))
		}
	})
}

// spaHandler serves the built UI, falling back to index.html for client routes.
func spaHandler(ui fs.FS) http.Handler {
	files := http.FileServer(http.FS(ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := ui.Open(p); err == nil {
				f.Close()
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		b, err := fs.ReadFile(ui, "index.html")
		if err != nil {
			http.Error(w, "UI not built: run `make web`", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	})
}

// ---- auth middleware ----

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var u *store.User
		var err error
		viaCookie := false
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			u, err = s.S.APITokenUser(r.Context(), auth.HashToken(strings.TrimPrefix(h, "Bearer ")))
		} else if c, cerr := r.Cookie(sessionCookie); cerr == nil {
			u, err = s.S.SessionUser(r.Context(), auth.HashToken(c.Value))
			viaCookie = true
		} else if t := r.URL.Query().Get("token"); t != "" && r.Method == http.MethodGet {
			u, err = s.S.APITokenUser(r.Context(), auth.HashToken(t))
		} else {
			err = errors.New("no credentials")
		}
		if err != nil || u == nil || u.Disabled {
			httpError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		// CSRF guard: cookie-authenticated writes must come from our UI (custom header).
		if viaCookie && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Goose") == "" {
			httpError(w, http.StatusForbidden, "missing X-Goose header")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

func (s *Server) require(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if store.RoleRank(user(r).Role) < store.RoleRank(role) {
				httpError(w, http.StatusForbidden, "requires "+role+" role")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func user(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpError(w, http.StatusNotFound, "not found")
	case errors.Is(err, engine.ErrForbidden):
		httpError(w, http.StatusForbidden, err.Error())
	default:
		if strings.Contains(err.Error(), "UNIQUE constraint") {
			httpError(w, http.StatusConflict, "already exists")
			return
		}
		httpError(w, http.StatusBadRequest, err.Error())
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20))
	if err := dec.Decode(v); err != nil {
		return errors.New("invalid JSON body: " + err.Error())
	}
	return nil
}

func idParam(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return n
}

func queryInt(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return v
	}
	return def
}
