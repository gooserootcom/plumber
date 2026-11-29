package api

import (
	"net/http"

	"goosecicd/internal/store"
)

// maxVariableSize bounds a single variable value (variables are plain config,
// not files).
const maxVariableSize = 64 << 10

func (s *Server) listVariables(w http.ResponseWriter, r *http.Request) {
	scope := int64(-1)
	if v := r.URL.Query().Get("pipeline_id"); v != "" {
		scope = int64(queryInt(r, "pipeline_id", 0))
	}
	list, err := s.S.ListVariables(r.Context(), scope)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(list))
}

func (s *Server) putVariable(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string `json:"name"`
		Value       string `json:"value"`
		PipelineID  int64  `json:"pipeline_id"`
		Description string `json:"description"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if !secretName.MatchString(in.Name) {
		httpError(w, 400, "variable names must look like ENV variables (letters, digits, underscore)")
		return
	}
	if len(in.Value) > maxVariableSize {
		httpError(w, 400, "variable value is too large (max 64 KiB)")
		return
	}
	if in.PipelineID != 0 {
		if _, err := s.S.GetPipeline(r.Context(), in.PipelineID); err != nil {
			s.fail(w, err)
			return
		}
	}
	v := &store.Variable{Name: in.Name, PipelineID: in.PipelineID, Value: in.Value, Description: in.Description, UpdatedBy: user(r).Username}
	if err := s.S.PutVariable(r.Context(), v); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "variable.put", in.Name, scopeLabel(in.PipelineID))
	writeJSON(w, 200, v)
}

func (s *Server) deleteVariable(w http.ResponseWriter, r *http.Request) {
	v, err := s.S.GetVariable(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.S.DeleteVariable(r.Context(), v.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "variable.delete", v.Name, scopeLabel(v.PipelineID))
	w.WriteHeader(204)
}
