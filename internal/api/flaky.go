package api

import (
	"fmt"
	"net/http"
	"strings"

	"goosecicd/internal/store"
)

// testHealth reports flaky and quarantined tests of a pipeline.
func (s *Server) testHealth(w http.ResponseWriter, r *http.Request) {
	id := idParam(r, "id")
	if _, err := s.S.GetPipeline(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	h, err := s.E.TestHealth(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// quarantineTest adds a test to the pipeline's quarantine.
func (s *Server) quarantineTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Suite  string `json:"suite"`
		Name   string `json:"name"`
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		httpError(w, http.StatusBadRequest, "name is required")
		return
	}
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	q := store.QuarantinedTest{Suite: in.Suite, Name: in.Name, Reason: strings.TrimSpace(in.Reason), CreatedBy: user(r).Username}
	if err := s.S.Quarantine(r.Context(), p.ID, q); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "test.quarantine", fmt.Sprintf("%s: %s", p.Name, store.TestKey(in.Suite, in.Name)), q.Reason)
	w.WriteHeader(http.StatusNoContent)
}

// releaseTest removes a test from quarantine (?suite=&name=).
func (s *Server) releaseTest(w http.ResponseWriter, r *http.Request) {
	p, err := s.S.GetPipeline(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	suite, name := r.URL.Query().Get("suite"), r.URL.Query().Get("name")
	ok, err := s.S.Unquarantine(r.Context(), p.ID, suite, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !ok {
		httpError(w, http.StatusNotFound, "that test is not quarantined")
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "test.release", fmt.Sprintf("%s: %s", p.Name, store.TestKey(suite, name)), "")
	w.WriteHeader(http.StatusNoContent)
}
