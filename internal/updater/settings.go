// Package updater ports vidora/docker_updater.py: a token-authenticated,
// loopback-independent Docker Compose updater that runs beside the application
// and only talks to the Docker Engine socket.
package updater

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	APIVersionMin = 41
	APIVersionMax = 45

	MaxBody        = 8 * 1024
	MaxResponse    = 4 * 1024 * 1024
	MaxPullLine    = 64 * 1024
	MaxPullBytes   = 64 * 1024 * 1024
	HealthTimeout  = 300
	HealthInterval = 2

	OperationLabel  = "io.vidora.updater.operation"
	RecoveryMessage = "無法自動還原容器，請管理者登入伺服器恢復服務；請勿刪除備份容器。"

	// Deployment modes (VIDORA_DEPLOY_MODE), mirroring internal/config. Under
	// bluegreen the deploy controller owns every container replacement and this
	// updater refuses in-place updates.
	DeployModeSingle    = "single"
	DeployModeBluegreen = "bluegreen"

	BluegreenRefusal = "此部署為 bluegreen 模式，原地 Docker 更新已停用；請使用部署控制器（zero-downtime-update.sh）進行更新。"
)

var (
	imageIDPattern       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	containerIDPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	tagPattern           = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	registryPattern      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$`)
	repositoryPattern    = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	tokenPattern         = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)
	versionPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+\-]{0,127}$`)
	platformPattern      = regexp.MustCompile(`^linux/[a-z0-9_]+(?:/[A-Za-z0-9_.-]+)?$`)
	volumeNamePattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	apiVersionPattern    = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})$`)
)

// SafeFailure is an intentionally user-safe diagnostic; it never carries a
// daemon response body.
type SafeFailure struct{ Message string }

func (e *SafeFailure) Error() string { return e.Message }

func safeFailure(message string) error { return &SafeFailure{Message: message} }

// EngineError mirrors the safe Engine API failure and keeps the HTTP status
// so callers can distinguish a missing container (404) from a broken daemon.
type EngineError struct {
	Status int
}

func (e *EngineError) Error() string { return "Docker 引擎操作失敗。" }

// UnsupportedEngine marks a daemon older than the API baseline.
type UnsupportedEngine struct{}

func (e *UnsupportedEngine) Error() string {
	return "Docker Engine 版本過舊（需 20.10／API 1.41 以上），原有服務未變更。"
}

// RequestFailure is an HTTP-level failure with a safe message.
type RequestFailure struct {
	Status  int
	Message string
}

func (e *RequestFailure) Error() string { return e.Message }

// Settings is the updater configuration.
type Settings struct {
	Token        string
	Host         string
	Port         int
	Target       string
	Image        string
	StateDir     string
	DockerSocket string
	SelfHostname string
	// Mode is VIDORA_DEPLOY_MODE; empty behaves exactly like single, so
	// programmatic settings from before the flag keep working unchanged.
	Mode string
}

// InPlaceUpdateAllowed reports whether the legacy stop-and-recreate flow may
// run. Only an explicit bluegreen deployment opts out — there, the deploy
// controller owns every container replacement.
func (s Settings) InPlaceUpdateAllowed() bool { return s.Mode != DeployModeBluegreen }

// SplitImage requires a named, explicitly tagged repository, including
// registry ports.
func SplitImage(image string) (repository, tag string, err error) {
	if len(image) > 255 || strings.Contains(image, "@") {
		return "", "", errors.New("invalid image")
	}
	index := strings.LastIndex(image, ":")
	if index < 0 {
		return "", "", errors.New("invalid image")
	}
	repository, tag = image[:index], image[index+1:]
	if !tagPattern.MatchString(tag) {
		return "", "", errors.New("invalid image")
	}
	components := strings.Split(repository, "/")
	if len(components) > 1 && (strings.Contains(components[0], ".") || strings.Contains(components[0], ":") ||
		components[0] == "localhost") {
		host := components[0]
		components = components[1:]
		hostname, port, hasPort := strings.Cut(host, ":")
		if !registryPattern.MatchString(hostname) {
			return "", "", errors.New("invalid registry")
		}
		if hasPort {
			if port == "" {
				return "", "", errors.New("invalid registry")
			}
			for _, char := range port {
				if char < '0' || char > '9' {
					return "", "", errors.New("invalid registry")
				}
			}
			number, convErr := strconv.Atoi(port)
			if convErr != nil || number < 1 || number > 65535 {
				return "", "", errors.New("invalid registry")
			}
		}
	}
	if len(components) == 0 {
		return "", "", errors.New("invalid repository")
	}
	for _, component := range components {
		if !repositoryPattern.MatchString(component) {
			return "", "", errors.New("invalid repository")
		}
	}
	return repository, tag, nil
}

// CanonicalRepository normalises Docker Hub names for comparisons.
func CanonicalRepository(repository string) string {
	parts := strings.Split(repository, "/")
	if len(parts) == 0 {
		return repository
	}
	if parts[0] == "docker.io" || parts[0] == "index.docker.io" {
		parts = parts[1:]
	} else if strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":") || parts[0] == "localhost" {
		return repository
	}
	if len(parts) == 1 {
		parts = append([]string{"library"}, parts...)
	}
	return "docker.io/" + strings.Join(parts, "/")
}

// Validate checks the same invariants as Settings.__post_init__.
func (s Settings) Validate() error {
	if !tokenPattern.MatchString(s.Token) {
		return errors.New("invalid updater token")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("invalid updater port")
	}
	if !containerNamePattern.MatchString(s.Target) {
		return errors.New("invalid target")
	}
	if _, _, err := SplitImage(s.Image); err != nil {
		return err
	}
	if s.Host == "" || !strings.HasPrefix(s.StateDir, "/") || !strings.HasPrefix(s.DockerSocket, "/") {
		return errors.New("invalid updater configuration")
	}
	if s.Mode != "" && s.Mode != DeployModeSingle && s.Mode != DeployModeBluegreen {
		return errors.New("invalid deploy mode")
	}
	return nil
}

// FromEnvironment reads VIDORA_UPDATER_* variables, defaulting like Python.
func FromEnvironment() (Settings, error) {
	return fromLookup(os.LookupEnv)
}

// fromLookup distinguishes unset variables from variables set to an empty
// string: Python treats a present-but-empty value as invalid rather than as a
// request for the default.
func fromLookup(lookup func(string) (string, bool)) (Settings, error) {
	hostname, _ := os.Hostname()
	port := 8080
	if raw, present := lookup("VIDORA_UPDATER_PORT"); present {
		value, err := strconv.Atoi(raw)
		if err != nil {
			return Settings{}, errors.New("invalid updater port")
		}
		port = value
	}
	settings := Settings{
		Token:        lookupOr(lookup, "VIDORA_UPDATER_TOKEN", ""),
		Host:         lookupOr(lookup, "VIDORA_UPDATER_HOST", "0.0.0.0"),
		Port:         port,
		Target:       lookupOr(lookup, "VIDORA_UPDATE_CONTAINER", "vidora"),
		Image:        lookupOr(lookup, "VIDORA_UPDATE_IMAGE", "es94111/vidora:latest"),
		StateDir:     lookupOr(lookup, "VIDORA_UPDATER_STATE_DIR", "/state"),
		DockerSocket: lookupOr(lookup, "VIDORA_DOCKER_SOCKET", "/var/run/docker.sock"),
		SelfHostname: hostname,
		Mode:         lookupOr(lookup, "VIDORA_DEPLOY_MODE", DeployModeSingle),
	}
	return settings, settings.Validate()
}

func lookupOr(lookup func(string) (string, bool), name, fallback string) string {
	if value, present := lookup(name); present {
		return value
	}
	return fallback
}
