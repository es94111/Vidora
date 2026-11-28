package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/es94111/vidora/internal/updateauth"
	"github.com/es94111/vidora/internal/version"
)

// MaxUpdateResponse is the largest status document the updater may return.
const MaxUpdateResponse = 16384

var (
	updatePhasePattern = regexp.MustCompile(`^(idle|checking|current|available|updating|restarting|succeeded|rolled_back|failed)$`)
	updateImagePattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

var updaterTransport = func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return transport
}()

// UpdateHTTPClient connects directly and refuses redirects so the private
// updater credential is sent only to the configured endpoint.
func UpdateHTTPClient() *http.Client {
	return &http.Client{
		Transport: updaterTransport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type updateConfiguration struct {
	scheme string
	host   string
	token  string
}

func (s *Service) updateConfig() (updateConfiguration, error) {
	raw := strings.TrimSpace(s.env("VIDORA_UPDATER_URL"))
	if raw == "" {
		return updateConfiguration{}, New(503,
			"尚未啟用網頁更新。請在原部署主機套用新版 Compose。")
	}
	legacyToken := s.env(updateauth.TokenEnv)
	token := strings.TrimSpace(legacyToken)
	if path := s.env(updateauth.FileEnv); legacyToken == "" && path != "" {
		var err error
		token, err = updateauth.ReadToken(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return updateConfiguration{}, New(503, "正在等待更新器建立通訊權杖。請確認 Compose 的 updater 已啟動。")
		case err != nil:
			return updateConfiguration{}, New(503, "無法讀取更新器權杖。請檢查 updater 的通訊權杖磁碟區。")
		}
	}
	configuration, err := parseUpdateURL(raw, token)
	if err != nil {
		return updateConfiguration{}, New(503,
			"更新服務設定不完整或無效；請檢查部署環境的 URL 與共用權杖。")
	}
	return configuration, nil
}

func parseUpdateURL(raw, token string) (updateConfiguration, error) {
	for _, char := range raw {
		if char < 32 || char == 127 || unicode.IsSpace(char) {
			return updateConfiguration{}, errInvalidUpdateConfiguration
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return updateConfiguration{}, errInvalidUpdateConfiguration
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return updateConfiguration{}, errInvalidUpdateConfiguration
	}
	if parsed.Hostname() == "" || parsed.Path != "" && parsed.Path != "/" ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return updateConfiguration{}, errInvalidUpdateConfiguration
	}
	if parsed.User != nil {
		username := parsed.User.Username()
		_, hasPassword := parsed.User.Password()
		if username != "" || hasPassword {
			return updateConfiguration{}, errInvalidUpdateConfiguration
		}
	}
	portText := parsed.Port()
	if portText != "" {
		number, convErr := strconv.Atoi(portText)
		if convErr != nil || number == 0 || number > 65535 {
			return updateConfiguration{}, errInvalidUpdateConfiguration
		}
	}
	if !updateauth.ValidToken(token) {
		return updateConfiguration{}, errInvalidUpdateConfiguration
	}
	return updateConfiguration{scheme: scheme, host: parsed.Host, token: token}, nil
}

var errInvalidUpdateConfiguration = &Error{Status: 503, Message: "invalid updater configuration"}

// publicUpdateStatus mirrors updates._public_status: it is an allowlist, and
// can_update is recomputed rather than trusted.
func publicUpdateStatus(payload any) (map[string]any, error) {
	object, ok := payload.(map[string]any)
	if !ok {
		return nil, errInvalidUpdateResponse
	}
	phase, _ := object["phase"].(string)
	if !updatePhasePattern.MatchString(phase) {
		return nil, errInvalidUpdateResponse
	}
	result := map[string]any{"phase": phase, "can_update": object["can_update"] == true}
	for _, field := range []string{"message", "current_version", "latest_version", "checked_at",
		"started_at", "finished_at", "operation_id"} {
		if value, ok := object[field].(string); ok {
			result[field] = truncateRunes(value, 512)
		} else {
			result[field] = nil
		}
	}
	for _, field := range []string{"current_image_id", "latest_image_id"} {
		value, ok := object[field].(string)
		if ok && updateImagePattern.MatchString(value) {
			result[field] = value
		} else {
			result[field] = ""
		}
	}
	current, _ := result["current_image_id"].(string)
	latest, _ := result["latest_image_id"].(string)
	result["can_update"] = result["can_update"].(bool) &&
		(phase == "available" || phase == "rolled_back") &&
		current != "" && latest != "" && latest != current
	return result, nil
}

var errInvalidUpdateResponse = &Error{Status: 503, Message: "invalid updater response"}

func (s *Service) updateRequest(ctx context.Context, configuration updateConfiguration, path string, payload any) (map[string]any, error) {
	var body io.Reader
	method := http.MethodGet
	if payload != nil {
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
		}
		body = bytes.NewReader(encoded)
		method = http.MethodPost
	}
	address := configuration.scheme + "://" + configuration.host + path
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
	}
	request.Header.Set("Authorization", "Bearer "+configuration.token)
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := UpdateHTTPClient().Do(request)
	if err != nil {
		return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
	}
	defer response.Body.Close()
	if response.StatusCode == 409 {
		return nil, New(409, "已有更新操作進行中，或檢查結果已變更；請重新整理狀態後再試。")
	}
	if response.StatusCode != 200 && response.StatusCode != 202 {
		return nil, New(503, "更新服務拒絕要求；請確認服務狀態、共用權杖與目標容器設定。")
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(response.Header.Get("Content-Type"), ";", 2)[0]))
	if contentType != "application/json" {
		return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, MaxUpdateResponse+1))
	if err != nil || len(raw) > MaxUpdateResponse {
		return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
	}
	result, err := publicUpdateStatus(decoded)
	if err != nil {
		return nil, New(503, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。")
	}
	result["configured"] = true
	result["reachable"] = true
	result["app_version"] = s.appVersion()
	result["build_commit"] = s.buildCommit()
	return result, nil
}

func (s *Service) appVersion() string {
	if value := strings.TrimSpace(s.env("VIDORA_VERSION")); value != "" {
		return value
	}
	return version.Version
}

func (s *Service) buildCommit() string {
	value := strings.TrimSpace(s.env("VIDORA_BUILD_COMMIT"))
	if len(value) > 40 {
		return value[:40]
	}
	return value
}

// requireUpdateExecutor enforces the optional account allowlist for Docker installs.
func (s *Service) requireUpdateExecutor(actor string) error {
	list := strings.TrimSpace(s.env("VIDORA_DEPLOY_EXECUTORS"))
	if list == "" {
		return nil
	}
	wanted := strings.ToLower(strings.TrimSpace(actor))
	for _, part := range strings.Split(list, ",") {
		if strings.ToLower(strings.TrimSpace(part)) == wanted {
			return nil
		}
	}
	return New(403, "此帳號未被授權執行更新（VIDORA_DEPLOY_EXECUTORS）。")
}

// UpdatesStatus is the administrator-facing, never-throwing status read.
func (s *Service) UpdatesStatus(ctx context.Context) map[string]any {
	configuration, err := s.updateConfig()
	if err == nil {
		var result map[string]any
		result, err = s.updateRequest(ctx, configuration, "/status", nil)
		if err == nil {
			return result
		}
	}
	message := "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。"
	if failure, ok := err.(*Error); ok {
		message = failure.Message
	}
	return map[string]any{
		"configured":   strings.TrimSpace(s.env("VIDORA_UPDATER_URL")) != "",
		"reachable":    false,
		"phase":        "unavailable",
		"can_update":   false,
		"message":      message,
		"app_version":  s.appVersion(),
		"build_commit": s.buildCommit(),
	}
}

// RequestUpdateOperation validates, audits, and forwards a check/install.
func (s *Service) RequestUpdateOperation(ctx context.Context, actor, operation string, payload any) (map[string]any, error) {
	object, ok := payload.(map[string]any)
	if !ok {
		return nil, New(400, "更新要求必須是 JSON 物件。")
	}
	if operation == "install" {
		if err := s.requireUpdateExecutor(actor); err != nil {
			return nil, err
		}
	}
	target := "latest"
	switch operation {
	case "check":
		if len(object) != 0 {
			return nil, New(400, "檢查更新不接受額外參數。")
		}
	case "install":
		expected, hasExpected := object["expected_image_id"].(string)
		confirm, _ := object["confirm"].(string)
		_, hasConfirm := object["confirm"]
		if len(object) != 2 || !hasConfirm || confirm != "UPDATE" || !hasExpected ||
			!updateImagePattern.MatchString(expected) {
			return nil, New(400, "請先檢查更新，並明確確認要安裝的映像版本。")
		}
		target = expected
	default:
		return nil, New(404, "找不到更新操作。")
	}
	configuration, err := s.updateConfig()
	if err != nil {
		return nil, err
	}
	if err := Audit(ctx, s.Store.DB(), actor, "update."+operation+".requested", target, ""); err != nil {
		return nil, err
	}
	path := "/check"
	if operation == "install" {
		path = "/update"
	}
	return s.updateRequest(ctx, configuration, path, object)
}
