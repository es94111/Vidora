package deploy

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Engine is the Docker surface the controller needs. Tests fake it; the real
// implementation speaks the Engine API over the Unix socket.
type Engine interface {
	InspectContainer(name string) (map[string]any, error)
	InspectImage(reference string) (map[string]any, error)
	ReadImageFile(image, path string) ([]byte, error)
	// PullImage fetches a reference first — create-container never pulls, so
	// judging an unpulled tag must pull before it reads (review issue 1).
	PullImage(image string) error
}

// EngineError mirrors the safe Docker failure without leaking daemon bodies.
type EngineError struct{ Status int }

func (e *EngineError) Error() string { return "Docker 引擎操作失敗。" }

// ErrNotFound marks a missing container, image or file.
var ErrNotFound = errors.New("找不到指定的 Docker 對象。")

// DockerEngine talks to the Engine API over the Unix socket. Only the
// controller mounts the socket.
type DockerEngine struct {
	socketPath string
	version    *int
	lock       sync.Mutex
}

// NewDockerEngine builds a client for one Docker socket.
func NewDockerEngine(socketPath string) *DockerEngine {
	return &DockerEngine{socketPath: socketPath}
}

func (e *DockerEngine) client() *http.Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", e.socketPath)
		},
		DisableKeepAlives: true,
	}
	return &http.Client{Transport: transport}
}

func (e *DockerEngine) apiPrefix() (string, error) {
	e.lock.Lock()
	defer e.lock.Unlock()
	if e.version == nil {
		response, err := e.client().Get("http://localhost/version")
		if err != nil {
			return "", &EngineError{}
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil || response.StatusCode != http.StatusOK {
			return "", &EngineError{Status: response.StatusCode}
		}
		payload := map[string]any{}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return "", &EngineError{}
		}
		value, _ := payload["ApiVersion"].(string)
		parts := strings.SplitN(value, ".", 2)
		major, err := strconv.Atoi(parts[0])
		if err != nil || major != 1 {
			return "", &EngineError{}
		}
		minor, _ := strconv.Atoi(parts[1])
		e.version = &minor
	}
	return "/v1." + strconv.Itoa(*e.version), nil
}

func (e *DockerEngine) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	prefix, err := e.apiPrefix()
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, &EngineError{}
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://localhost"+prefix+path, reader)
	if err != nil {
		return nil, &EngineError{}
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := e.client().Do(request)
	if err != nil {
		return nil, &EngineError{}
	}
	return response, nil
}

func decodeObject(response *http.Response, target any) error {
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case response.StatusCode < 200 || response.StatusCode >= 300:
		io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		return &EngineError{Status: response.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return &EngineError{}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return &EngineError{}
	}
	return nil
}

// InspectContainer returns one container's state by name or id.
func (e *DockerEngine) InspectContainer(name string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if err := decodeObject(response, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// InspectImage returns one image's state by reference.
func (e *DockerEngine) InspectImage(reference string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodGet, "/images/"+url.PathEscape(reference)+"/json", nil)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if err := decodeObject(response, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// ReadImageFile extracts one file from an image without starting it: a scratch
// container is created, its filesystem archived and the container removed. The
// deploy controller reads compat.json this way before a candidate ever boots
// (plan §3.3).
func (e *DockerEngine) ReadImageFile(image, filePath string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	created, err := e.request(ctx, http.MethodPost,
		"/containers/create?name="+url.QueryEscape("vidora-deploy-read-"+strconv.FormatInt(now().UnixNano(), 10)),
		map[string]any{"Image": image})
	if err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if err := decodeObject(created, &payload); err != nil {
		return nil, err
	}
	id, _ := payload["Id"].(string)
	if id == "" {
		return nil, &EngineError{}
	}
	defer e.removeContainer(id)

	archive, err := e.request(ctx, http.MethodGet,
		"/containers/"+url.PathEscape(id)+"/archive?path="+url.QueryEscape(filePath), nil)
	if err != nil {
		return nil, err
	}
	defer archive.Body.Close()
	if archive.StatusCode == http.StatusNotFound {
		io.Copy(io.Discard, io.LimitReader(archive.Body, 1<<20))
		return nil, ErrNotFound
	}
	if archive.StatusCode < 200 || archive.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(archive.Body, 1<<20))
		return nil, &EngineError{Status: archive.StatusCode}
	}
	return readTarFile(io.LimitReader(archive.Body, 8<<20), path.Base(filePath))
}

func (e *DockerEngine) removeContainer(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id)+"?force=true", nil)
	if err == nil {
		io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
	}
}

// readTarFile pulls one named entry out of a Docker archive stream.
func readTarFile(reader io.Reader, name string) ([]byte, error) {
	entries := tar.NewReader(reader)
	for {
		header, err := entries.Next()
		if errors.Is(err, io.EOF) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, &EngineError{}
		}
		if path.Base(header.Name) == name && header.Typeflag == tar.TypeReg {
			content, err := io.ReadAll(io.LimitReader(entries, 4<<20))
			if err != nil {
				return nil, &EngineError{}
			}
			return content, nil
		}
	}
}

// ContainerState summarises one colour's container reality for reconcile.
type ContainerState struct {
	Name    string
	Running bool
	Image   string
}

// PullImage pulls one reference and fails on the first error event.
func (e *DockerEngine) PullImage(image string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodPost,
		"/images/create?fromImage="+url.QueryEscape(image), nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		return &EngineError{Status: response.StatusCode}
	}
	scanner := bufio.NewReader(io.LimitReader(response.Body, 64<<20))
	for {
		line, readErr := scanner.ReadString('\n')
		if strings.Contains(line, `"error"`) {
			return &EngineError{}
		}
		if readErr != nil {
			// Only a clean EOF ends a successful pull; a truncated progress
			// stream means the pull did not finish (review issue 8).
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return &EngineError{}
		}
	}
}

// CreateContainer creates one container from a Docker specification.
func (e *DockerEngine) CreateContainer(name string, specification map[string]any, platform string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	path := "/containers/create?name=" + url.QueryEscape(name)
	if platform != "" {
		path += "&platform=" + url.QueryEscape(platform)
	}
	response, err := e.request(ctx, http.MethodPost, path, specification)
	if err != nil {
		return "", err
	}
	payload := map[string]any{}
	if err := decodeObject(response, &payload); err != nil {
		return "", err
	}
	id, _ := payload["Id"].(string)
	if id == "" {
		return "", &EngineError{}
	}
	return id, nil
}

// StartContainer starts one created container.
func (e *DockerEngine) StartContainer(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodPost,
		"/containers/"+url.PathEscape(id)+"/start", nil)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	// 304 = already started: an idempotent success.
	if (response.StatusCode < 200 || response.StatusCode >= 300) && response.StatusCode != http.StatusNotModified {
		return &EngineError{Status: response.StatusCode}
	}
	return nil
}

// RemoveContainer removes one container by name or id.
func (e *DockerEngine) RemoveContainer(name string, force bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodDelete,
		"/containers/"+url.PathEscape(name)+"?force="+boolQuery(force), nil)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	// 404 = already removed: an idempotent success.
	if (response.StatusCode < 200 || response.StatusCode >= 300) && response.StatusCode != http.StatusNotFound {
		return &EngineError{Status: response.StatusCode}
	}
	return nil
}

// StopContainer gracefully stops one container, bounded by timeout seconds.
func (e *DockerEngine) StopContainer(name string, timeout int) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout+30)*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodPost,
		"/containers/"+url.PathEscape(name)+"/stop?t="+strconv.Itoa(timeout), nil)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	// 304 = already stopped: an idempotent success (review issue 7).
	if (response.StatusCode < 200 || response.StatusCode >= 300) && response.StatusCode != http.StatusNotModified {
		return &EngineError{Status: response.StatusCode}
	}
	return nil
}

// KillSignal delivers one signal (e.g. USR1/USR2 role transitions) to a
// container without stopping it.
func (e *DockerEngine) KillSignal(name, signal string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	response, err := e.request(ctx, http.MethodPost,
		"/containers/"+url.PathEscape(name)+"/kill?signal="+url.QueryEscape(signal), nil)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	// 409 = not running: the role signal has nothing to wake, and an already
	// exited colour must not fail a recovery.
	if (response.StatusCode < 200 || response.StatusCode >= 300) && response.StatusCode != http.StatusConflict {
		return &EngineError{Status: response.StatusCode}
	}
	return nil
}

// ConnectNetwork attaches one container to a network with an endpoint config.
func (e *DockerEngine) ConnectNetwork(network, id string, endpoint map[string]any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body := map[string]any{"Container": id}
	if len(endpoint) > 0 {
		body["EndpointConfig"] = endpoint
	}
	response, err := e.request(ctx, http.MethodPost,
		"/networks/"+url.PathEscape(network)+"/connect", body)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &EngineError{Status: response.StatusCode}
	}
	return nil
}

func boolQuery(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

// InspectColour summarises a colour container; a missing container is a state
// of its own, not an error.
func InspectColour(engine Engine, name string) (ContainerState, error) {
	state := ContainerState{Name: name}
	container, err := engine.InspectContainer(name)
	if errors.Is(err, ErrNotFound) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if running, _ := asMap(container["State"])["Running"].(bool); running {
		state.Running = true
	}
	if image, _ := container["Image"].(string); image != "" {
		state.Image = image
	}
	return state, nil
}

func asMap(value any) map[string]any {
	result, _ := value.(map[string]any)
	if result == nil {
		return map[string]any{}
	}
	return result
}

// String renders the state for reports.
func (s ContainerState) String() string {
	running := "stopped"
	if s.Running {
		running = "running"
	}
	return fmt.Sprintf("%s (%s, %s)", s.Name, running, s.Image)
}
