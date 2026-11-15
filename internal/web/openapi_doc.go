package web

import (
	"net/http"

	"github.com/es94111/vidora/internal/openapi"
)

// openAPIDoc serves the embedded OpenAPI Description verbatim so deployed
// instances expose exactly the description shipped in the binary.
func (s *Server) openAPIDoc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openapi.YAML)
}
