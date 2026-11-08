package deploy

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// servePull fakes the Engine API surface PullImage walks: the version
// handshake plus /images/create answered by handler.
func servePull(t *testing.T, version string, handler http.HandlerFunc) string {
	t.Helper()
	socket := filepath.Join(socketDir(t), "docker-pull.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := strings.TrimPrefix(r.URL.Path, "/v1.45")
			switch {
			case path == "/version":
				w.Write([]byte(`{"ApiVersion":"` + version + `"}`))
			default:
				handler(w, r)
			}
		})}
		server.Serve(listener)
	}()
	return socket
}

func pullError(t *testing.T, engine *DockerEngine) *EngineError {
	t.Helper()
	err := engine.PullImage("example/vidora:v1")
	if err == nil {
		t.Fatal("pull must fail")
	}
	var engineErr *EngineError
	if !errors.As(err, &engineErr) {
		t.Fatalf("error = %v, want *EngineError", err)
	}
	return engineErr
}

// A refused pull names its class and keeps the daemon body out of the message.
func TestPullImageReportsRegistryRefusal(t *testing.T) {
	socket := servePull(t, "1.45", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"Pulling from example/vidora"}` + "\n"))
		w.Write([]byte(`{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}` + "\n"))
	})
	failure := pullError(t, NewDockerEngine(socket))
	if failure.Kind != enginePullRefused {
		t.Fatalf("kind = %q, want %q", failure.Kind, enginePullRefused)
	}
	message := failure.Error()
	if !strings.Contains(message, "拉取映像被拒") || !strings.Contains(message, "映像不存在或倉庫需登入") {
		t.Fatalf("message = %q", message)
	}
	if strings.Contains(message, "manifest unknown") {
		t.Fatalf("message leaked the daemon body: %q", message)
	}
}

// A non-2xx answer to the pull names its HTTP status.
func TestPullImageReportsHTTPRefusal(t *testing.T) {
	socket := servePull(t, "1.45", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"message":"daemon body stays private"}`))
	})
	failure := pullError(t, NewDockerEngine(socket))
	if failure.Kind != enginePullRefused || failure.Status != http.StatusInternalServerError {
		t.Fatalf("failure = %+v", failure)
	}
	message := failure.Error()
	if !strings.Contains(message, "引擎回應 500") || strings.Contains(message, "daemon body") {
		t.Fatalf("message = %q", message)
	}
}

// A progress stream cut before completion is a failed pull, not a success —
// including a stream that runs into the size cap.
func TestPullImageReportsTruncatedStream(t *testing.T) {
	socket := servePull(t, "1.45", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "4096")
		w.Write([]byte(`{"status":"Pulling fs layer"}`))
	})
	failure := pullError(t, NewDockerEngine(socket))
	if failure.Kind != enginePullIncomplete {
		t.Fatalf("failure = %+v", failure)
	}
	if !strings.Contains(failure.Error(), "完成前中斷") {
		t.Fatalf("message = %q", failure.Error())
	}
}

// A clean stream that ends at EOF is the only success.
func TestPullImageAcceptsCleanStream(t *testing.T) {
	socket := servePull(t, "1.45", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"Status: Downloaded newer image for example/vidora:v1"}` + "\n"))
	})
	if err := NewDockerEngine(socket).PullImage("example/vidora:v1"); err != nil {
		t.Fatalf("pull = %v", err)
	}
}

// An unreachable engine names its socket — the message the panel shows must
// point at the controller channel, not at a generic engine failure.
func TestPullImageSocketFailureNamesTheSocket(t *testing.T) {
	missing := filepath.Join(socketDir(t), "absent-docker.sock")
	failure := pullError(t, NewDockerEngine(missing))
	if failure.Kind != engineSocketUnusable || failure.Socket != missing {
		t.Fatalf("failure = %+v", failure)
	}
	message := failure.Error()
	if !strings.Contains(message, "無法連線") || !strings.Contains(message, missing) || !strings.Contains(message, "runbook.md §7") {
		t.Fatalf("message = %q", message)
	}
}

// A handshake that does not speak the expected API is its own class.
func TestPullImageVersionHandshakeFailure(t *testing.T) {
	socket := servePull(t, "2.0", func(w http.ResponseWriter, r *http.Request) {})
	failure := pullError(t, NewDockerEngine(socket))
	if failure.Kind != engineVersionUnknown || !strings.Contains(failure.Error(), "版本協商") {
		t.Fatalf("failure = %+v", failure)
	}
}
