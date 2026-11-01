package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type engineRequest struct {
	method string
	uri    string
	body   []byte
}

type daemonFixture struct {
	lock     sync.Mutex
	requests []engineRequest
	handler  func(http.ResponseWriter, *http.Request)
}

func startDaemon(t *testing.T, handler func(http.ResponseWriter, *http.Request)) (*DockerEngine, *daemonFixture) {
	t.Helper()
	directory, err := os.MkdirTemp("", "vu")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	socket := filepath.Join(directory, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &daemonFixture{handler: handler}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		fixture.lock.Lock()
		fixture.requests = append(fixture.requests, engineRequest{request.Method, request.RequestURI, body})
		fixture.lock.Unlock()
		fixture.handler(writer, request)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return NewDockerEngine(socket), fixture
}

func versionHandler(version string) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			fmt.Fprintf(writer, `{"ApiVersion":%q}`, version)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		io.WriteString(writer, `{"Id":"`+strings.Repeat("a", 64)+`"}`)
	}
}

func TestNegotiatesAndCapsAPIVersion(t *testing.T) {
	cases := []struct {
		version string
		prefix  string
		old     bool
	}{
		{"1.41", "/v1.41", false},
		{"1.43", "/v1.43", false},
		{"1.46", "/v1.45", false},
		{"2.0", "/v1.45", false},
		{"1.40", "", true},
	}
	for _, test := range cases {
		t.Run(test.version, func(t *testing.T) {
			engine, fixture := startDaemon(t, versionHandler(test.version))
			_, err := engine.InspectContainer("abc")
			if test.old {
				if _, ok := err.(*UnsupportedEngine); !ok {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := engine.InspectImage("def"); err != nil {
				t.Fatal(err)
			}
			fixture.lock.Lock()
			defer fixture.lock.Unlock()
			negotiations := 0
			for _, request := range fixture.requests {
				if request.uri == "/version" {
					negotiations++
				}
			}
			if negotiations != 1 {
				t.Fatalf("negotiations = %d", negotiations)
			}
			if uri := fixture.requests[len(fixture.requests)-1].uri; uri != test.prefix+"/images/def/json" {
				t.Fatalf("uri = %q", uri)
			}
		})
	}
}

func TestNegotiateRejectsMalformedVersion(t *testing.T) {
	for _, version := range []string{"", "1", "1.41.0", "unknown"} {
		t.Run(version, func(t *testing.T) {
			engine, _ := startDaemon(t, versionHandler(version))
			if _, err := engine.InspectContainer("abc"); err == nil {
				t.Fatal("expected error")
			} else if _, ok := err.(*EngineError); !ok {
				t.Fatalf("err = %T %v", err, err)
			}
		})
	}
}

func TestInspectEscapesIdentifier(t *testing.T) {
	engine, fixture := startDaemon(t, versionHandler("1.45"))
	if _, err := engine.InspectContainer("a/b c"); err != nil {
		t.Fatal(err)
	}
	fixture.lock.Lock()
	defer fixture.lock.Unlock()
	if got := fixture.requests[1].uri; got != "/v1.45/containers/a%2Fb%20c/json" {
		t.Fatalf("uri = %q", got)
	}
}

func TestPullImageStreamsAndRejectsErrors(t *testing.T) {
	success := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
			return
		}
		io.WriteString(writer, `{"status":"Pulling"}`+"\n"+`{"status":"Done"}`+"\n")
	}
	engine, fixture := startDaemon(t, success)
	if err := engine.PullImage("registry.test:5000/es94111/vidora:latest", "linux/amd64"); err != nil {
		t.Fatal(err)
	}
	fixture.lock.Lock()
	uri := fixture.requests[len(fixture.requests)-1].uri
	fixture.lock.Unlock()
	if !strings.HasPrefix(uri, "/v1.45/images/create?") || !strings.Contains(uri, "fromImage=registry.test%3A5000%2Fes94111%2Fvidora") ||
		!strings.Contains(uri, "tag=latest") || !strings.Contains(uri, "platform=linux%2Famd64") {
		t.Fatalf("uri = %q", uri)
	}

	failure := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
			return
		}
		io.WriteString(writer, `{"errorDetail":{"message":"denied"}}`+"\n")
	}
	engine, _ = startDaemon(t, failure)
	if err := engine.PullImage("es94111/vidora:latest", "linux/amd64"); err == nil {
		t.Fatal("expected error")
	}

	empty := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
			return
		}
	}
	engine, _ = startDaemon(t, empty)
	if err := engine.PullImage("es94111/vidora:latest", "linux/amd64"); err == nil {
		t.Fatal("expected error")
	}
}

func TestEngineOperationsMatchContract(t *testing.T) {
	handler := func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/version":
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
		case strings.HasSuffix(request.URL.Path, "/stop"):
			writer.WriteHeader(304)
		case strings.HasSuffix(request.URL.Path, "/rename"):
			writer.WriteHeader(204)
		case strings.HasSuffix(request.URL.Path, "/create"):
			writer.WriteHeader(201)
			io.WriteString(writer, `{"Id":"`+strings.Repeat("b", 64)+`"}`)
		case strings.HasSuffix(request.URL.Path, "/start"):
			writer.WriteHeader(304)
		case request.Method == http.MethodDelete:
			writer.WriteHeader(204)
		case strings.Contains(request.URL.Path, "/networks/"):
			writer.WriteHeader(200)
		default:
			writer.WriteHeader(200)
			io.WriteString(writer, `{}`)
		}
	}
	engine, fixture := startDaemon(t, handler)
	if err := engine.StopContainer("abc", 10); err != nil {
		t.Fatal(err)
	}
	if err := engine.RenameContainer("abc", "backup"); err != nil {
		t.Fatal(err)
	}
	identifier, err := engine.CreateContainer("vidora", map[string]any{"Image": "sha256:" + strings.Repeat("1", 64)}, "linux/amd64")
	if err != nil || identifier != strings.Repeat("b", 64) {
		t.Fatalf("identifier = %q err = %v", identifier, err)
	}
	if err := engine.StartContainer("abc"); err != nil {
		t.Fatal(err)
	}
	if err := engine.RemoveContainer("abc", true); err != nil {
		t.Fatal(err)
	}
	if err := engine.DisconnectNetwork("bridge", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := engine.ConnectNetwork("bridge", "abc", map[string]any{"Aliases": []any{"x"}}); err != nil {
		t.Fatal(err)
	}
	fixture.lock.Lock()
	defer fixture.lock.Unlock()
	uris := []string{}
	for _, request := range fixture.requests {
		uris = append(uris, request.method+" "+request.uri)
	}
	expected := []string{
		"GET /version",
		"POST /v1.45/containers/abc/stop?t=10",
		"POST /v1.45/containers/abc/rename?name=backup",
		"POST /v1.45/containers/create?name=vidora&platform=linux%2Famd64",
		"POST /v1.45/containers/abc/start",
		"DELETE /v1.45/containers/abc?force=true&v=false",
		"POST /v1.45/networks/bridge/disconnect",
		"POST /v1.45/networks/bridge/connect",
	}
	if strings.Join(uris, "\n") != strings.Join(expected, "\n") {
		t.Fatalf("requests:\n%s", strings.Join(uris, "\n"))
	}
	var body map[string]any
	if err := json.Unmarshal(fixture.requests[7].body, &body); err != nil {
		t.Fatal(err)
	}
	if body["Container"] != "abc" || body["EndpointConfig"] == nil {
		t.Fatalf("connect body = %s", fixture.requests[7].body)
	}
}

func TestEngineRejectsInvalidCreateResponse(t *testing.T) {
	handler := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
			return
		}
		writer.WriteHeader(201)
		io.WriteString(writer, `{"Id":"short"}`)
	}
	engine, _ := startDaemon(t, handler)
	if _, err := engine.CreateContainer("vidora", map[string]any{}, "linux/amd64"); err == nil {
		t.Fatal("expected error")
	}
}

func TestEngineTimeoutAndOversizeResponse(t *testing.T) {
	handler := func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
			return
		}
		writer.WriteHeader(200)
		io.WriteString(writer, strings.Repeat(" ", MaxResponse+1))
	}
	engine, _ := startDaemon(t, handler)
	if _, err := engine.InspectContainer("abc"); err == nil {
		t.Fatal("expected error")
	}
}

func TestEngineStatusMismatch(t *testing.T) {
	engine, _ := startDaemon(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/version" {
			io.WriteString(writer, `{"ApiVersion":"1.45"}`)
			return
		}
		writer.WriteHeader(500)
	})
	_, err := engine.InspectContainer("abc")
	engineError, ok := err.(*EngineError)
	if !ok || engineError.Status != 500 {
		t.Fatalf("err = %v", err)
	}
}
