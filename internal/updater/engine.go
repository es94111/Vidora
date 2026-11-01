package updater

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DockerEngine speaks the Engine API over the Unix socket. Only this process
// mounts the socket.
type DockerEngine struct {
	socketPath string
	version    *int
	lock       sync.Mutex
}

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
		version, err := e.negotiate()
		if err != nil {
			return "", err
		}
		e.version = &version
	}
	return "/v" + strconv.Itoa(*e.version/100) + "." + strconv.Itoa(*e.version%100), nil
}

func (e *DockerEngine) negotiate() (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/version", nil)
	if err != nil {
		return 0, &EngineError{}
	}
	response, err := e.client().Do(request)
	if err != nil {
		return 0, &EngineError{}
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return 0, &EngineError{Status: response.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, MaxResponse+1))
	if err != nil || len(raw) > MaxResponse {
		return 0, &EngineError{}
	}
	var payload map[string]any
	if err := decodeJSON(raw, &payload); err != nil {
		return 0, &EngineError{}
	}
	value, _ := payload["ApiVersion"].(string)
	match := apiVersionPattern.FindStringSubmatch(value)
	if match == nil {
		return 0, &EngineError{}
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major < 1 || (major == 1 && minor < APIVersionMin) {
		return 0, &UnsupportedEngine{}
	}
	if major > 1 || minor > APIVersionMax {
		return 1*100 + APIVersionMax, nil
	}
	return major*100 + minor, nil
}

func decodeJSON(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(target)
}

func (e *DockerEngine) request(ctx context.Context, method, path string, body any, hasBody bool, expected []int, timeout time.Duration) (any, error) {
	prefix, err := e.apiPrefix()
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if hasBody {
		encoded, err := marshalASCII(body)
		if err != nil {
			return nil, &EngineError{}
		}
		reader = bytes.NewReader(encoded)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, "http://localhost"+prefix+path, reader)
	if err != nil {
		return nil, &EngineError{}
	}
	if hasBody {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := e.client().Do(request)
	if err != nil {
		return nil, &EngineError{}
	}
	defer response.Body.Close()
	if !containsStatus(expected, response.StatusCode) {
		return nil, &EngineError{Status: response.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, MaxResponse+1))
	if err != nil || len(raw) > MaxResponse {
		return nil, &EngineError{}
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var payload any
	if err := decodeJSON(raw, &payload); err != nil {
		return nil, &EngineError{}
	}
	return payload, nil
}

func containsStatus(values []int, status int) bool {
	for _, value := range values {
		if value == status {
			return true
		}
	}
	return false
}

func (e *DockerEngine) InspectContainer(identifier string) (map[string]any, error) {
	payload, err := e.request(context.Background(), http.MethodGet,
		"/containers/"+url.PathEscape(identifier)+"/json", nil, false, []int{200}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	result, ok := payload.(map[string]any)
	if !ok {
		return nil, &EngineError{}
	}
	return result, nil
}

func (e *DockerEngine) InspectImage(identifier string) (map[string]any, error) {
	payload, err := e.request(context.Background(), http.MethodGet,
		"/images/"+url.PathEscape(identifier)+"/json", nil, false, []int{200}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	result, ok := payload.(map[string]any)
	if !ok {
		return nil, &EngineError{}
	}
	return result, nil
}

// PullImage streams the pull progress and refuses on the first error event.
func (e *DockerEngine) PullImage(image, platform string) error {
	repository, tag, err := SplitImage(image)
	if err != nil {
		return &EngineError{}
	}
	prefix, err := e.apiPrefix()
	if err != nil {
		return err
	}
	query := url.Values{}
	query.Set("fromImage", repository)
	query.Set("tag", tag)
	query.Set("platform", platform)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://localhost"+prefix+"/images/create?"+query.Encode(), bytes.NewReader(nil))
	if err != nil {
		return &EngineError{}
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := e.client().Do(request)
	if err != nil {
		return &EngineError{}
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return &EngineError{Status: response.StatusCode}
	}
	deadline := time.Now().Add(1800 * time.Second)
	reader := bufio.NewReaderSize(response.Body, MaxPullLine+2)
	count := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			count += len(line)
			if len(line) > MaxPullLine || count > MaxPullBytes || time.Now().After(deadline) {
				return &EngineError{}
			}
			if strings.TrimSpace(string(line)) != "" {
				var event map[string]any
				if err := decodeJSON(line, &event); err != nil {
					return &EngineError{}
				}
				if _, found := event["error"]; found {
					return &EngineError{}
				}
				if _, found := event["errorDetail"]; found {
					return &EngineError{}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return &EngineError{}
		}
	}
	if count == 0 {
		return &EngineError{}
	}
	return nil
}

func (e *DockerEngine) StopContainer(identifier string, timeout int) error {
	path := "/containers/" + url.PathEscape(identifier) + "/stop?" + url.Values{"t": {strconv.Itoa(timeout)}}.Encode()
	_, err := e.request(context.Background(), http.MethodPost, path, nil, false, []int{204, 304}, time.Duration(timeout+15)*time.Second)
	return err
}

func (e *DockerEngine) RenameContainer(identifier, name string) error {
	path := "/containers/" + url.PathEscape(identifier) + "/rename?" + url.Values{"name": {name}}.Encode()
	_, err := e.request(context.Background(), http.MethodPost, path, nil, false, []int{204}, 30*time.Second)
	return err
}

func (e *DockerEngine) CreateContainer(name string, specification map[string]any, platform string) (string, error) {
	path := "/containers/create?" + url.Values{"name": {name}, "platform": {platform}}.Encode()
	payload, err := e.request(context.Background(), http.MethodPost, path, specification, true, []int{201}, 30*time.Second)
	if err != nil {
		return "", err
	}
	result, ok := payload.(map[string]any)
	if !ok {
		return "", &EngineError{}
	}
	identifier, _ := result["Id"].(string)
	if !containerIDPattern.MatchString(identifier) {
		return "", &EngineError{}
	}
	return identifier, nil
}

func (e *DockerEngine) StartContainer(identifier string) error {
	_, err := e.request(context.Background(), http.MethodPost,
		"/containers/"+url.PathEscape(identifier)+"/start", nil, false, []int{204, 304}, 30*time.Second)
	return err
}

func (e *DockerEngine) RemoveContainer(identifier string, force bool) error {
	query := url.Values{"v": {"false"}}
	if force {
		query.Set("force", "true")
	} else {
		query.Set("force", "false")
	}
	_, err := e.request(context.Background(), http.MethodDelete,
		"/containers/"+url.PathEscape(identifier)+"?"+query.Encode(), nil, false, []int{204}, 30*time.Second)
	return err
}

func (e *DockerEngine) DisconnectNetwork(network, identifier string) error {
	body := map[string]any{"Container": identifier, "Force": true}
	_, err := e.request(context.Background(), http.MethodPost,
		"/networks/"+url.PathEscape(network)+"/disconnect", body, true, []int{200}, 30*time.Second)
	return err
}

func (e *DockerEngine) ConnectNetwork(network, identifier string, endpoint map[string]any) error {
	body := map[string]any{"Container": identifier, "EndpointConfig": endpoint}
	_, err := e.request(context.Background(), http.MethodPost,
		"/networks/"+url.PathEscape(network)+"/connect", body, true, []int{200}, 30*time.Second)
	return err
}

var _ Engine = (*DockerEngine)(nil)
