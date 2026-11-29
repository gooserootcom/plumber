package api

import (
	"fmt"
	"net/http"
	"strings"

	"goosecicd/internal/engine"
)

// getStorage returns disk usage of the server and every agent, with the housekeeping policy.
func (s *Server) getStorage(w http.ResponseWriter, r *http.Request) {
	o, err := s.E.Storage(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, o)
}

// cleanStorage deletes artifacts now and starts or queues cache/Docker cleanup on agents.
func (s *Server) cleanStorage(w http.ResponseWriter, r *http.Request) {
	var in engine.CleanRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if in.ArtifactsOlderThanDays < 0 {
		httpError(w, 400, "artifacts_older_than_days must be 0 or more")
		return
	}
	if !in.Artifacts && !in.Agent.Any() {
		httpError(w, 400, "choose something to clean")
		return
	}
	out, err := s.E.CleanStorage(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	var what []string
	if in.Artifacts {
		what = append(what, fmt.Sprintf("artifacts(older_than_days=%d, removed=%d)", in.ArtifactsOlderThanDays, out.ArtifactsRemoved))
	}
	for _, o := range []struct {
		name string
		on   bool
	}{{"caches", in.Agent.Caches}, {"tool_caches", in.Agent.ToolCaches}, {"workspaces", in.Agent.Workspaces}, {"docker", in.Agent.Docker}, {"docker_all", in.Agent.DockerAll}} {
		if o.on {
			what = append(what, o.name)
		}
	}
	detail := strings.Join(what, ", ")
	if len(out.Agents) > 0 {
		detail += " on " + strings.Join(out.Agents, ", ")
	}
	s.S.Audit(r.Context(), user(r).Username, "storage.clean", "", detail)
	writeJSON(w, 200, out)
}
