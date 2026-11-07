package deploy

import (
	"archive/tar"
	"bytes"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// serveDocker fakes the Engine API surface ReadImageFile uses.
func serveDocker(t *testing.T) string {
	t.Helper()
	socket := filepath.Join(socketDir(t), "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	created := false
	go func() {
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The client negotiates an API version prefix ("/v1.45"); match on
			// the bare resource path like a real daemon router would.
			path := strings.TrimPrefix(r.URL.Path, "/v1.45")
			switch {
			case path == "/version":
				w.Write([]byte(`{"ApiVersion":"1.45"}`))
			case r.Method == http.MethodPost && strings.HasPrefix(path, "/containers/create"):
				created = true
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(`{"Id":"scratch"}`))
			case r.Method == http.MethodGet && path == "/containers/scratch/archive":
				if !created {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var buffer bytes.Buffer
				entry := tar.NewWriter(&buffer)
				content := []byte(`{"app_version":"9.9.9"}`)
				entry.WriteHeader(&tar.Header{
					Name: "usr/local/share/vidora/compat.json",
					Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg,
				})
				entry.Write(content)
				entry.Close()
				w.Header().Set("Content-Type", "application/x-tar")
				w.Write(buffer.Bytes())
			case r.Method == http.MethodDelete && path == "/containers/scratch":
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && strings.HasPrefix(path, "/containers/"):
				if strings.HasSuffix(path, "/json") && strings.Contains(path, "missing") {
					w.WriteHeader(http.StatusNotFound)
					w.Write([]byte(`{"message":"no such container"}`))
					return
				}
				w.Write([]byte(`{"Id":"c1","State":{"Running":true},"Image":"sha256:one"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})}
		server.Serve(listener)
	}()
	return socket
}

// TestReadImageFileExtractsCompat pins the pre-boot manifest read: create a
// scratch container, copy the file out, remove the container.
func TestReadImageFileExtractsCompat(t *testing.T) {
	engine := NewDockerEngine(serveDocker(t))
	raw, err := engine.ReadImageFile("img", "/usr/local/share/vidora/compat.json")
	if err != nil || !strings.Contains(string(raw), "app_version") {
		t.Fatalf("read = %q, %v", raw, err)
	}
	if _, err := engine.ReadImageFile("img", "/usr/local/share/vidora/missing.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing file = %v, want ErrNotFound", err)
	}
}

// TestInspectContainerMapping pins the reality read reconcile builds on.
func TestInspectContainerMapping(t *testing.T) {
	engine := NewDockerEngine(serveDocker(t))
	state, err := InspectColour(engine, "vidora-blue")
	if err != nil || !state.Running || state.Image != "sha256:one" {
		t.Fatalf("state = %+v, %v", state, err)
	}
	missing, err := InspectColour(engine, "vidora-missing")
	if err != nil || missing.Running || missing.Name != "vidora-missing" {
		t.Fatalf("missing = %+v, %v", missing, err)
	}
}
