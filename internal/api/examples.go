package api

import (
	"net/http"

	"goosecicd/examples"
)

// listExamples returns the example pipelines embedded from examples/*.yml.
func (s *Server) listExamples(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, examples.List())
}
