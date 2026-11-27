package api

import (
	"net/http"
	"sync"

	docguide "goosecicd/docs/guide"
)

var (
	guideOnce sync.Once
	guide     *docguide.Guide
	guideErr  error
)

// getDocs returns the embedded user guide (sections and Markdown pages).
func (s *Server) getDocs(w http.ResponseWriter, r *http.Request) {
	guideOnce.Do(func() { guide, guideErr = docguide.Load() })
	if guideErr != nil {
		httpError(w, http.StatusInternalServerError, guideErr.Error())
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, guide)
}
