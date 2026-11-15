package web

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/es94111/vidora/internal/openapi"
)

// TestOpenAPIDocServesEmbeddedFileVerbatim guards FR-009: the runtime document
// must be byte-identical to the single source of truth embedded in the binary.
func TestOpenAPIDocServesEmbeddedFileVerbatim(t *testing.T) {
	server := newStaticServer(t)
	defer server.Close()

	rec := request(t, server, http.MethodGet, "/openapi.yaml")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.yaml 回 %d，應為 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/yaml; charset=utf-8" {
		t.Fatalf("Content-Type 為 %q，應為 application/yaml; charset=utf-8", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control 為 %q，應為 no-store", cc)
	}
	if !bytes.Equal(rec.Body.Bytes(), openapi.YAML) {
		t.Fatal("GET /openapi.yaml 內容與 embed 檔不一致（違反單一事實來源）")
	}
}

// TestOpenAPIDocMethodContract follows the shared s.get convention: other
// methods answer 405 with Allow: GET, HEAD.
func TestOpenAPIDocMethodContract(t *testing.T) {
	server := newStaticServer(t)
	defer server.Close()

	rec := request(t, server, http.MethodPost, "/openapi.yaml")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /openapi.yaml 回 %d，應為 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow 為 %q，應為 \"GET, HEAD\"", allow)
	}
}
