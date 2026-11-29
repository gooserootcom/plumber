package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"goosecicd/internal/auth"
	"goosecicd/internal/engine"
	"goosecicd/internal/runner"
	"goosecicd/internal/store"
)

const agentKey ctxKey = 2

func contextWithoutCancel(r *http.Request) context.Context { return context.WithoutCancel(r.Context()) }

// RegistrationToken returns (creating if needed) the shared agent registration token.
func RegistrationToken(ctx context.Context, st *store.Store) string {
	t := st.Setting(ctx, "agents.registration_token")
	if t == "" {
		t = auth.NewToken("gar_")
		_ = st.SetSetting(ctx, "agents.registration_token", t)
	}
	return t
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// agentRegister exchanges the registration token for a per-agent token.
func (s *Server) agentRegister(w http.ResponseWriter, r *http.Request) {
	want := RegistrationToken(r.Context(), s.S)
	if subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(want)) != 1 {
		httpError(w, 401, "invalid registration token")
		return
	}
	var in struct {
		Name      string   `json:"name"`
		Labels    []string `json:"labels"`
		Capacity  int      `json:"capacity"`
		Version   string   `json:"version"`
		OS        string   `json:"os"`
		Arch      string   `json:"arch"`
		Executors []string `json:"executors"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		httpError(w, 400, "agent name is required")
		return
	}
	if ex, err := s.S.ListAgents(r.Context()); err == nil {
		for _, a := range ex {
			if a.Name == in.Name && a.Builtin {
				httpError(w, 409, "name is reserved by the built-in agent")
				return
			}
		}
	}
	if in.Capacity < 1 {
		in.Capacity = 1
	}
	tok := auth.NewToken("gag_")
	a := &store.Agent{Name: in.Name, Labels: in.Labels, Capacity: in.Capacity, Version: in.Version, OS: in.OS, Arch: in.Arch,
		Executors: in.Executors, TokenHash: auth.HashToken(tok)}
	if err := s.S.UpsertAgent(r.Context(), a); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), "agent:"+a.Name, "agent.register", a.Name, strings.Join(a.Labels, ","))
	writeJSON(w, 200, map[string]any{"agent_id": a.ID, "token": tok})
}

func (s *Server) agentAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, err := s.S.AgentByToken(r.Context(), auth.HashToken(bearer(r)))
		if err != nil {
			httpError(w, 401, "invalid agent token")
			return
		}
		_ = s.S.TouchAgent(r.Context(), a.ID)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentKey, a)))
	})
}

func agentOf(r *http.Request) *store.Agent { return r.Context().Value(agentKey).(*store.Agent) }

// agentPing keeps the agent online. Newer agents send storage usage and clean results, and get
// the housekeeping policy and any pending manual clean back.
func (s *Server) agentPing(w http.ResponseWriter, r *http.Request) {
	var in engine.AgentHeartbeatIn
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) // empty body from older agents
	out := s.E.AgentStorageHeartbeat(r.Context(), agentOf(r).ID, in)
	writeJSON(w, 200, map[string]any{"ok": true, "disabled": agentOf(r).Disabled, "housekeeping": out.Housekeeping, "clean": out.Clean})
}

// agentLease long-polls for up to 25s for a job.
func (s *Server) agentLease(w http.ResponseWriter, r *http.Request) {
	a := agentOf(r)
	deadline := time.After(25 * time.Second)
	for {
		as, err := s.E.Lease(r.Context(), a)
		if err != nil {
			s.fail(w, err)
			return
		}
		if as != nil {
			writeJSON(w, 200, as)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-s.E.WaitForWork():
		case <-time.After(3 * time.Second):
		}
		if cur, err := s.S.GetAgent(r.Context(), a.ID); err == nil {
			a = cur
		}
	}
}

func (s *Server) agentLog(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.E.AgentLog(r.Context(), agentOf(r).ID, idParam(r, "id"), b); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) agentSteps(w http.ResponseWriter, r *http.Request) {
	var steps []store.StepState
	if err := decode(r, &steps); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.E.AgentSteps(r.Context(), agentOf(r).ID, idParam(r, "id"), steps); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) agentArtifact(w http.ResponseWriter, r *http.Request) {
	max := int64(2 << 30)
	if err := s.E.AgentArtifact(r.Context(), agentOf(r).ID, idParam(r, "id"), r.URL.Query().Get("path"), io.LimitReader(r.Body, max)); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) agentTests(w http.ResponseWriter, r *http.Request) {
	var cases []store.TestCase
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&cases); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.E.AgentTests(r.Context(), agentOf(r).ID, idParam(r, "id"), cases); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) agentJobHeartbeat(w http.ResponseWriter, r *http.Request) {
	c, err := s.E.AgentHeartbeat(r.Context(), agentOf(r).ID, idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"cancelled": c})
}

func (s *Server) agentComplete(w http.ResponseWriter, r *http.Request) {
	var res runner.Result
	if err := decode(r, &res); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.E.AgentComplete(r.Context(), agentOf(r).ID, idParam(r, "id"), res); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

// ---- admin ----

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	as, err := s.S.ListAgents(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"agents": nonNil(as), "server_url": s.E.ServerURL()}
	if user(r).Role == store.RoleAdmin {
		out["registration_token"] = RegistrationToken(r.Context(), s.S)
	}
	writeJSON(w, 200, out)
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) {
	a, err := s.S.GetAgent(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Labels   []string `json:"labels"`
		Capacity int      `json:"capacity"`
		Disabled *bool    `json:"disabled"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if in.Disabled != nil {
		_ = s.S.SetAgentDisabled(r.Context(), a.ID, *in.Disabled)
	}
	if in.Labels != nil || in.Capacity > 0 {
		labels, capacity := a.Labels, a.Capacity
		if in.Labels != nil {
			labels = in.Labels
		}
		if in.Capacity > 0 {
			capacity = in.Capacity
		}
		_ = s.S.UpdateAgentConfig(r.Context(), a.ID, labels, capacity)
	}
	s.S.Audit(r.Context(), user(r).Username, "agent.update", a.Name, "")
	s.E.Kick()
	w.WriteHeader(204)
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	a, err := s.S.GetAgent(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if a.Builtin {
		httpError(w, 400, "the built-in agent cannot be removed; disable it instead")
		return
	}
	if err := s.S.DeleteAgent(r.Context(), a.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "agent.delete", a.Name, "")
	w.WriteHeader(204)
}

func (s *Server) rotateAgentToken(w http.ResponseWriter, r *http.Request) {
	t := auth.NewToken("gar_")
	_ = s.S.SetSetting(r.Context(), "agents.registration_token", t)
	s.S.Audit(r.Context(), user(r).Username, "agents.token_rotate", "", "")
	writeJSON(w, 200, map[string]string{"registration_token": t})
}
