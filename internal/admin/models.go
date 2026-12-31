package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/es94111/vidora/internal/ai"
)

// Completion and transcription are injectable because the provider HTTP layer
// lands in PR-11d; the administrator interface only needs to drive them.
type Completer func(ctx context.Context, owner, operation string, messages []map[string]any, provider ai.Provider) (string, error)

// Transcriber runs one speech-to-text request for the administrator test.
type Transcriber func(ctx context.Context, owner, operation, audioPath string, provider ai.Provider) (map[string]any, error)

const (
	testCompletionPrompt      = "SAY HI"
	testCompletionReplyLimit  = 500
	modelListLimit            = 500
	modelListResponseLimit    = 1_048_576
	providerRequestTimeout    = 15 * time.Second
	transcriptionKind         = "transcription"
	chatKind                  = "chat"
	modelRoleChat             = "chat"
	modelRoleTranscription    = "transcription"
	modelRoleOther            = "other"
	modelRoleUnsupportedLabel = "unsupported"
)

// TestCompletionTimeout bounds the SAY HI inference inside an administrator
// connection test. Models probe plus inference must finish well inside the
// 60-second read timeout a typical reverse proxy applies, so a slow provider
// yields a clear timeout message instead of a proxy-generated 502.
const TestCompletionTimeout = 30 * time.Second

var modelSeparator = regexp.MustCompile(`[^a-z0-9]+`)

var modelChatFamilies = []string{
	"gpt", "chatgpt", "gemini", "gemma", "learnlm", "claude", "command", "aya", "llama",
	"mistral", "mixtral", "ministral", "magistral", "pixtral", "codestral", "devstral",
	"qwen", "deepseek", "grok", "sonar", "phi", "yi", "glm", "chatglm", "minimax", "kimi",
	"moonshot", "ernie", "doubao", "spark", "hunyuan", "baichuan", "internlm", "jamba",
	"dbrx", "nemotron", "mercury", "granite", "olmo", "solar", "hermes", "wizardlm",
	"vicuna", "zephyr", "openchat", "falcon", "mpt", "rwkv", "nova", "titan", "llava",
	"internvl", "qwq", "minicpm",
}

var modelChatTokens = map[string]bool{
	"chat": true, "instruct": true, "reasoner": true, "thinking": true, "coder": true,
	"codex": true, "vision": true, "vl": true, "omni": true, "audio": true, "assistant": true,
}

var modelTranscriptionPrefixes = []string{
	"whisper", "transcribe", "transcription", "asr", "stt", "paraformer", "sensevoice",
	"funasr", "wav2vec", "chirp", "scribe", "recognition", "voxtral",
}

var modelUnsupportedPrefixes = []string{
	"embed", "bge", "gte", "voyage", "moderation", "guard", "shield", "safety", "rerank",
	"ocr", "tts", "eleven", "chatterbox", "cosyvoice", "orpheus", "kokoro", "zonos",
	"vibevoice", "sonic", "image", "imagen", "imgen", "dall", "flux", "sdxl", "seedream",
	"seededit", "recraft", "ideogram", "kolors", "midjourney", "wanx", "video", "veo",
	"sora", "kling", "seedance", "runway", "hailuo", "pika", "realtime", "live", "bidi",
}

var modelUnsupportedPhrases = []string{
	"nano-banana", "gemini-omni", "native-audio", "native_audio", "text-to-speech",
	"text_to_speech", "deep-research", "computer-use", "stable-diffusion",
}

var modelUnsupportedMethods = map[string]bool{
	"embedcontent": true, "predict": true, "predictlongrunning": true, "bidigeneratecontent": true,
}

var modelOPattern = regexp.MustCompile(`^o[1-9][0-9]*$`)

func hasTokenPrefix(tokens []string, prefixes []string) bool {
	for _, token := range tokens {
		for _, prefix := range prefixes {
			if strings.HasPrefix(token, prefix) {
				return true
			}
		}
	}
	return false
}

// ModelRole classifies a model from its name and provider metadata. An
// unfamiliar model stays "other" so the picker never hides it by guessing.
func ModelRole(identifier string, methods []string) string {
	value := strings.ToLower(identifier)
	tokens := []string{}
	for _, token := range modelSeparator.Split(value, -1) {
		if token != "" {
			tokens = append(tokens, token)
		}
	}
	methodSet := map[string]bool{}
	for _, method := range methods {
		methodSet[strings.ToLower(method)] = true
	}
	// A speech-to-text name wins over the transport: Gemini Transcribe has a
	// unary and a -live variant, and both belong under transcription.
	if hasTokenPrefix(tokens, modelTranscriptionPrefixes) {
		return modelRoleTranscription
	}
	for method := range methodSet {
		if modelUnsupportedMethods[method] {
			return modelRoleUnsupportedLabel
		}
	}
	if hasTokenPrefix(tokens, []string{"realtime", "live", "bidi"}) {
		return modelRoleUnsupportedLabel
	}
	for index, token := range tokens {
		if token == "speech" && index+1 < len(tokens) && isDigits(tokens[index+1]) {
			return modelRoleUnsupportedLabel
		}
	}
	if hasTokenPrefix(tokens, modelUnsupportedPrefixes) {
		return modelRoleUnsupportedLabel
	}
	for _, phrase := range modelUnsupportedPhrases {
		if strings.Contains(value, phrase) {
			return modelRoleUnsupportedLabel
		}
	}
	for _, token := range tokens {
		for _, family := range modelChatFamilies {
			if strings.HasPrefix(token, family) {
				return modelRoleChat
			}
		}
		if modelOPattern.MatchString(token) {
			return modelRoleChat
		}
		if modelChatTokens[token] {
			return modelRoleChat
		}
	}
	if methodSet["generatecontent"] {
		return modelRoleChat
	}
	return modelRoleOther
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

type catalogueModel struct {
	id      string
	label   string
	methods []string
	role    string
}

// ParseModels reads the model list a provider returns. Both the Gemini and the
// OpenAI shapes are accepted because a gateway may answer either.
func ParseModels(payload any, wireProtocol string) ([]map[string]any, error) {
	var candidates []any
	switch typed := payload.(type) {
	case []any:
		candidates = typed
	case map[string]any:
		if list, ok := typed["data"].([]any); ok {
			candidates = list
		} else if list, ok := typed["models"].([]any); ok {
			candidates = list
		}
	}
	if candidates == nil {
		return nil, New(502, "供應商模型清單格式無法解析。")
	}
	seen := map[string]bool{}
	models := []catalogueModel{}
	for _, item := range candidates {
		identifier, label := "", ""
		methods := []string{}
		switch typed := item.(type) {
		case string:
			identifier = typed
		case map[string]any:
			if wireProtocol == "gemini" {
				identifier = firstString(typed["name"], typed["id"])
				label = firstString(typed["displayName"], typed["display_name"])
			} else {
				identifier = firstString(typed["id"], typed["name"], typed["model"])
				label = firstString(typed["display_name"], typed["displayName"])
			}
			raw := typed["supportedGenerationMethods"]
			if raw == nil {
				raw = typed["methods"]
			}
			if list, ok := raw.([]any); ok {
				for _, value := range list {
					text, isText := value.(string)
					text = strings.TrimSpace(text)
					if !isText || text == "" {
						continue
					}
					methods = append(methods, truncateRunes(text, 40))
					if len(methods) == 16 {
						break
					}
				}
			}
		}
		identifier = strings.TrimSpace(identifier)
		if wireProtocol == "gemini" {
			identifier = strings.TrimPrefix(identifier, "models/")
		}
		if identifier == "" || len([]rune(identifier)) > 160 || hasControl(identifier) {
			continue
		}
		label = strings.TrimSpace(label)
		if label == "" || len([]rune(label)) > 200 || hasControl(label) {
			label = identifier
		}
		if seen[identifier] {
			continue
		}
		seen[identifier] = true
		models = append(models, catalogueModel{
			id: identifier, label: label, methods: methods,
			role: ModelRole(identifier, methods),
		})
	}
	sort.SliceStable(models, func(left, right int) bool {
		leftLabel, rightLabel := strings.ToLower(models[left].label), strings.ToLower(models[right].label)
		if leftLabel != rightLabel {
			return leftLabel < rightLabel
		}
		return strings.ToLower(models[left].id) < strings.ToLower(models[right].id)
	})
	items := make([]map[string]any, 0, len(models))
	for _, model := range models {
		items = append(items, map[string]any{"id": model.id, "label": model.label, "methods": model.methods, "role": model.role})
	}
	return items, nil
}

func firstString(values ...any) string {
	for _, value := range values {
		if text, ok := value.(string); ok {
			return text
		}
	}
	return ""
}

func publicModel(model map[string]any) map[string]any {
	return map[string]any{
		"id":      model["id"],
		"label":   model["label"],
		"methods": model["methods"],
	}
}

// maiModelCatalogue is the model list a Microsoft Foundry or Azure speech
// endpoint serves. Those resources answer Fast Transcription and the MAI
// Realtime API instead of an OpenAI /models catalogue, so the picker shows the
// MAI deployments Vidora drives.
func maiModelCatalogue() []map[string]any {
	entries := []struct {
		id      string
		methods []string
	}{
		{ai.MAIBatchTranscriptionModel, []string{"transcribe"}},
		{ai.MAINewerTranscriptionModel, []string{"transcribe"}},
		{ai.MAITranscriptionModel, []string{"realtime"}},
	}
	models := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		models = append(models, map[string]any{
			"id": entry.id, "label": entry.id, "methods": entry.methods,
			"role": ModelRole(entry.id, entry.methods),
		})
	}
	return models
}

// testMAIBatchEndpoint checks a Fast Transcription endpoint the way the API
// authenticates: an empty request carries no audio, so a valid key passes
// authentication and the empty body is refused with a 4xx answer — proving the
// URL routes and the key is accepted without running inference or being billed.
func (s *Service) testMAIBatchEndpoint(ctx context.Context, actor, baseURL, key, serviceID string,
	start time.Time) (map[string]any, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ai.MAIBatchURL(baseURL), nil)
	if err != nil {
		return nil, New(502, "MAI 轉錄服務位址無法解析。")
	}
	request.Header.Set("Ocp-Apim-Subscription-Key", key)
	response, err := s.modelListClient().Do(request)
	if err != nil {
		detail := providerFailureDetail(err, baseURL, "auto")
		_ = Audit(ctx, s.Store.DB(), actor, "service.test_failed", serviceID, "")
		return nil, New(502, "無法連線 Fast Transcription 端點"+detail+"，請檢查服務網址、金鑰與伺服器網路；未送出推論請求。")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, modelListResponseLimit))
	status := response.StatusCode
	reached := (status >= 200 && status < 300) ||
		(status >= 400 && status < 500 && status != http.StatusUnauthorized &&
			status != http.StatusForbidden && status != http.StatusNotFound)
	if !reached {
		_ = Audit(ctx, s.Store.DB(), actor, "service.test_failed", serviceID, "")
		message := fmt.Sprintf("Fast Transcription 端點檢查失敗（供應商回應 %d）；供應商回應內容未保存。", status)
		switch status {
		case http.StatusUnauthorized, http.StatusForbidden:
			message += ai.AuthFailureHint
		case http.StatusNotFound:
			message += "請確認服務網址為資源根網址（https://<resource>.cognitiveservices.azure.com）" +
				"或區域端點（https://<region>.api.cognitive.microsoft.com）。"
		}
		return nil, New(502, message)
	}
	_ = Audit(ctx, s.Store.DB(), actor, "service.test", serviceID, "")
	return map[string]any{
		"ok": true, "message": "Fast Transcription 端點與金鑰檢查成功；轉錄推論請使用「測試轉錄」。",
		"latency_ms": int(time.Since(start).Milliseconds()),
	}, nil
}

func modelsEndpoint(baseURL, protocol, key string) (string, http.Header) {
	headers := http.Header{}
	if ai.ResolveProtocol(baseURL, protocol) == "gemini" {
		headers.Set("x-goog-api-key", key)
		return ai.GeminiAPIRoots(baseURL)[0] + "/models", headers
	}
	headers.Set("Authorization", "Bearer "+key)
	return ai.ReachableURL(ai.OpenAIBase(baseURL, protocol) + "/models"), headers
}

// providerFailureDetail adds the hint that tells an operator what to fix.
func providerFailureDetail(err error, baseURL, protocol string) string {
	detail := ""
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		var dnsErr *net.DNSError
		if errors.As(urlErr.Err, &dnsErr) {
			return "（無法解析供應商主機名稱）"
		}
		if errors.Is(urlErr.Err, syscall.ECONNREFUSED) {
			return "（連線被拒絕）"
		}
	}
	var httpErr *httpStatusError
	if errors.As(err, &httpErr) {
		detail = fmt.Sprintf("（供應商回應 %d）", httpErr.status)
		if httpErr.status == 401 || httpErr.status == 403 {
			detail += ai.AuthFailureHint
		} else if httpErr.status == 400 && ai.ResolveProtocol(baseURL, protocol) == "gemini" {
			detail += "；若使用 Google Gemini，請確認金鑰是 Gemini API 金鑰，而非其他供應商的金鑰"
		}
	}
	return detail
}

type httpStatusError struct{ status int }

func (e *httpStatusError) Error() string { return fmt.Sprintf("provider status %d", e.status) }

func (s *Service) modelListClient() *http.Client {
	client := &http.Client{
		Timeout: providerRequestTimeout,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client
}

// readModelBody downloads a model list, refusing a redirect and an oversized
// answer before it is buffered.
func (s *Service) readModelBody(ctx context.Context, url string, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header = headers
	response, err := s.modelListClient().Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &httpStatusError{status: response.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, modelListResponseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > modelListResponseLimit {
		return nil, New(502, "供應商模型清單回應過大。")
	}
	return body, nil
}

// ListModels reads a provider catalogue for the service picker.
func (s *Service) ListModels(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	baseURL, err := BaseURL(valueOr(payload, "base_url", ""))
	if err != nil {
		return nil, err
	}
	protocol := "auto"
	if raw, ok := payload["protocol"]; ok {
		text, isText := raw.(string)
		if !isText || !knownProtocol(text) {
			return nil, New(400, "API 格式不正確。")
		}
		protocol = text
	}
	kind, ok := payload["kind"].(string)
	if !ok || (kind != chatKind && kind != transcriptionKind) {
		return nil, New(400, "服務類型只支援 chat 或 transcription。")
	}
	secret := ""
	if raw, ok := payload["secret"]; ok && raw != nil {
		text, isText := raw.(string)
		if !isText {
			return nil, New(400, "金鑰格式不正確。")
		}
		secret = strings.TrimSpace(text)
	}
	key := ""
	target := ""
	if secret != "" {
		if key, err = Text(secret, "金鑰", 4096); err != nil {
			return nil, err
		}
		target = SafeEndpoint(baseURL)
	} else {
		keyID, err := OptionalText(valueOr(payload, "key_id", ""), "綁定金鑰", 100)
		if err != nil {
			return nil, err
		}
		if keyID == "" {
			return nil, New(400, "請選擇 AI 金鑰，或輸入臨時 API Key 以讀取模型清單。")
		}
		if err := serviceKeyExists(ctx, s.Store.DB(), keyID); err != nil {
			return nil, err
		}
		if key, err = s.KeyValue(ctx, keyID); err != nil {
			return nil, err
		}
		target = keyID
	}
	if key == "" {
		return nil, New(409, "此服務尚無可用金鑰。")
	}
	wireProtocol := ai.ResolveProtocol(baseURL, protocol)
	start := time.Now()
	models := []map[string]any{}
	if kind == transcriptionKind && ai.TranscriptionProtocol(ai.Provider{BaseURL: baseURL, Protocol: protocol}) == "mai" {
		// Microsoft Foundry and Azure speech endpoints answer Fast
		// Transcription instead of an OpenAI /models catalogue, so the picker
		// shows the MAI deployments Vidora drives without probing the network.
		models = maiModelCatalogue()
	} else {
		url, headers := modelsEndpoint(baseURL, protocol, key)
		body, err := s.readModelBody(ctx, url, headers)
		if err != nil {
			var adminErr *Error
			if errors.As(err, &adminErr) {
				_ = Audit(ctx, s.Store.DB(), actor, "service.models_failed", target, "")
				return nil, err
			}
			detail := providerFailureDetail(err, baseURL, protocol)
			_ = Audit(ctx, s.Store.DB(), actor, "service.models_failed", target, "")
			return nil, New(502, "無法讀取供應商模型清單"+detail+"，請檢查網址、金鑰與伺服器網路。")
		}
		var data any
		if err := json.Unmarshal(body, &data); err != nil {
			_ = Audit(ctx, s.Store.DB(), actor, "service.models_failed", target, "")
			return nil, New(502, "供應商模型清單格式無法解析。")
		}
		models, err = ParseModels(data, wireProtocol)
		if err != nil {
			_ = Audit(ctx, s.Store.DB(), actor, "service.models_failed", target, "")
			return nil, err
		}
	}
	elapsed := int(time.Since(start).Milliseconds())
	recommended := []map[string]any{}
	other := []map[string]any{}
	for _, model := range models {
		switch model["role"] {
		case kind:
			recommended = append(recommended, model)
		case modelRoleOther:
			other = append(other, model)
		}
	}
	filtered := len(models) - len(recommended) - len(other)
	truncated := len(recommended)+len(other) > modelListLimit
	_ = Audit(ctx, s.Store.DB(), actor, "service.models", target, jsonDetail(
		"kind", kind, "count", len(recommended), "other", len(other), "filtered", filtered,
		"protocol", wireProtocol, "temporary_key", secret != ""))
	displayed := recommended[:min(len(recommended), modelListLimit)]
	remaining := max(modelListLimit-len(displayed), 0)
	otherItems := other[:min(len(other), remaining)]
	publicRecommended := make([]map[string]any, 0, len(displayed))
	for _, model := range displayed {
		publicRecommended = append(publicRecommended, publicModel(model))
	}
	publicOther := make([]map[string]any, 0, len(otherItems))
	for _, model := range otherItems {
		publicOther = append(publicOther, publicModel(model))
	}
	return map[string]any{
		"kind": kind, "models": publicRecommended, "other": publicOther,
		"total": len(recommended), "other_total": len(other), "filtered": filtered,
		"truncated": truncated, "latency_ms": elapsed,
	}, nil
}

// transcriptionTestProvider resolves the service a test-transcription click
// targets, including the environment default.
func (s *Service) transcriptionTestProvider(ctx context.Context, serviceID string) (ai.Provider, error) {
	providers := s.providers()
	if kind, ok := strings.CutPrefix(serviceID, "env-"); ok {
		if kind != transcriptionKind {
			return ai.Provider{}, New(400, "只能對語音轉錄服務執行轉錄測試。")
		}
		provider, found := providers[kind]
		if !found {
			return ai.Provider{}, New(404, "找不到 AI 服務。")
		}
		provider.ServiceID = serviceID
		provider.ServiceName = "環境預設 / transcription"
		provider.KeyID = "environment:" + transcriptionKind
		return provider, nil
	}
	rows, err := queryMaps(ctx, s.Store.DB(), "SELECT * FROM ai_services WHERE id = ?", serviceID)
	if err != nil {
		return ai.Provider{}, err
	}
	if len(rows) == 0 {
		return ai.Provider{}, New(404, "找不到 AI 服務。")
	}
	row := rows[0]
	if stringValue(row["kind"]) != transcriptionKind {
		return ai.Provider{}, New(400, "只能對語音轉錄服務執行轉錄測試。")
	}
	key, err := s.KeyValue(ctx, stringValue(row["key_id"]))
	if err != nil {
		return ai.Provider{}, err
	}
	return ai.Provider{
		APIKey: key, BaseURL: stringValue(row["base_url"]), Model: stringValue(row["model"]),
		Protocol: stringValue(row["protocol"]), ModelIsExplicit: true,
		ServiceID: serviceID, ServiceName: stringValue(row["name"]), KeyID: stringValue(row["key_id"]),
		Voters: stringValue(row["voters"]),
	}, nil
}

func transcriptionTestError(err error) string {
	message := err.Error()
	if strings.Contains(message, "供應商回應內容未保存。") {
		if strings.Contains(message, "AI 服務回應 404") {
			return message + " 請確認所選 API 格式、端點與轉錄模型支援此請求。"
		}
		return message
	}
	for _, prefix := range []string{"這台 Mac 的轉錄服務", "MLX 轉錄只能", "Gemini 轉錄服務沒有收到音訊", "Gemini 轉錄服務沒有回傳文字", ai.MissingAudioHint} {
		if strings.HasPrefix(message, prefix) {
			return message
		}
	}
	if strings.HasPrefix(message, "無法連線 Gemini Live 轉錄") {
		return "無法連線至 Gemini Live 轉錄服務；請檢查服務網址、金鑰與網路 WebSocket 連線。"
	}
	if strings.HasPrefix(message, "Gemini Live 轉錄") {
		return message
	}
	if strings.HasPrefix(message, "無法連線 MAI 串流轉錄") {
		return "無法連線至 MAI 串流轉錄服務；請檢查服務網址、金鑰與網路 WebSocket 連線。"
	}
	if strings.HasPrefix(message, "MAI 轉錄") || strings.HasPrefix(message, "MAI 串流轉錄") {
		return message
	}
	if strings.HasPrefix(message, "無法連線至 AI 服務：") {
		return "無法連線至轉錄服務；請檢查服務網址與伺服器網路設定。"
	}
	return "轉錄測試失敗；未保存音訊或供應商回應內容。請確認模型、端點與音訊格式。"
}

// TestTranscription runs one real transcription with the saved service.
func (s *Service) TestTranscription(ctx context.Context, actor, serviceID, audioPath string) (map[string]any, error) {
	provider, err := s.transcriptionTestProvider(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	if provider.APIKey == "" {
		return nil, New(409, "此服務尚無可用金鑰。")
	}
	start := time.Now()
	transcription, err := s.transcribe()(ctx, actor, "管理員轉錄模型測試", audioPath, provider)
	if err != nil {
		_ = Audit(ctx, s.Store.DB(), actor, "service.transcription_test_failed", serviceID, "")
		return nil, New(502, transcriptionTestError(err))
	}
	elapsed := int(time.Since(start).Milliseconds())
	text := ""
	if value, ok := transcription["text"].(string); ok {
		text = strings.TrimSpace(value)
	}
	segmentCount := 0
	switch segments := transcription["segments"].(type) {
	case []map[string]any:
		segmentCount = len(segments)
	case []any:
		segmentCount = len(segments)
	}
	characterCount := len([]rune(text))
	if characterCount == 0 && segmentCount == 0 {
		_ = Audit(ctx, s.Store.DB(), actor, "service.transcription_test_failed", serviceID, "")
		return nil, New(502, "轉錄模型未回傳可用文字；未保存音訊或供應商回應內容。")
	}
	_ = Audit(ctx, s.Store.DB(), actor, "service.transcription_test", serviceID,
		fmt.Sprintf("characters=%d segments=%d", characterCount, segmentCount))
	return map[string]any{
		"ok": true, "message": "實際轉錄推論成功；音訊與逐字稿均未保存。",
		"latency_ms": elapsed, "character_count": characterCount, "segment_count": segmentCount,
	}, nil
}

func (s *Service) transcribe() Transcriber {
	if s.Transcribe == nil {
		return func(context.Context, string, string, string, ai.Provider) (map[string]any, error) {
			return nil, errNotWired
		}
	}
	return s.Transcribe
}

func (s *Service) complete() Completer {
	if s.Complete == nil {
		return func(context.Context, string, string, []map[string]any, ai.Provider) (string, error) {
			return "", errNotWired
		}
	}
	return s.Complete
}

func chatTestError(err error) string {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return "測試推論逾時，供應商未在時限內回覆；未保存提示詞或供應商回應內容。"
	}
	message := err.Error()
	for _, prefix := range []string{"AI 服務回應", "無法連線至 AI 服務", "AI 服務在 "} {
		if strings.HasPrefix(message, prefix) {
			return "測試推論失敗：" + message
		}
	}
	return "測試推論失敗；未保存提示詞或供應商回應內容。請確認模型、端點與 API 格式。"
}

// TestService checks that the provider answers, then sends one tiny completion
// for a chat service.
func (s *Service) TestService(ctx context.Context, actor, serviceID string) (map[string]any, error) {
	providers := s.providers()
	kind, baseURL, protocol, key, model, name, keyID := "", "", "auto", "", "", "", ""
	if envKind, ok := strings.CutPrefix(serviceID, "env-"); ok {
		provider, found := providers[envKind]
		if !found {
			return nil, New(404, "找不到 AI 服務。")
		}
		validated, err := BaseURL(provider.BaseURL)
		if err != nil {
			return nil, err
		}
		kind, baseURL = envKind, validated
		protocol, key, model = protocolOf(provider), provider.APIKey, provider.Model
		name, keyID = "環境預設 / "+envKind, "environment:"+envKind
	} else {
		rows, err := queryMaps(ctx, s.Store.DB(), "SELECT * FROM ai_services WHERE id = ?", serviceID)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, New(404, "找不到 AI 服務。")
		}
		row := rows[0]
		kind = stringValue(row["kind"])
		baseURL, protocol = stringValue(row["base_url"]), stringValue(defaultString(row["protocol"], "auto"))
		if key, err = s.KeyValue(ctx, stringValue(row["key_id"])); err != nil {
			return nil, err
		}
		model, name, keyID = stringValue(row["model"]), stringValue(row["name"]), stringValue(row["key_id"])
	}
	if key == "" {
		return nil, New(409, "此服務尚無可用金鑰。")
	}
	start := time.Now()
	if kind == transcriptionKind &&
		ai.TranscriptionProtocol(ai.Provider{BaseURL: baseURL, Protocol: protocol, Model: model}) == "mai" {
		effective := strings.TrimSpace(model)
		if effective == "" {
			effective = ai.TranscriptionModelDefault(baseURL, protocol)
		}
		if ai.IsMAIBatchModel(effective) {
			return s.testMAIBatchEndpoint(ctx, actor, baseURL, key, serviceID, start)
		}
		// The streaming model answers on a WebSocket instead of a model
		// catalogue; the transcription test drives that path for real.
		_ = Audit(ctx, s.Store.DB(), actor, "service.test", serviceID, "")
		return map[string]any{
			"ok": true, "message": "MAI 串流轉錄以 WebSocket 串流，無模型清單可讀取；連線與推論請使用「測試轉錄」驗證。",
			"latency_ms": int(time.Since(start).Milliseconds()),
		}, nil
	}
	url, headers := modelsEndpoint(baseURL, protocol, key)
	if _, err := s.readModelBody(ctx, url, headers); err != nil {
		var adminErr *Error
		if errors.As(err, &adminErr) {
			return nil, err
		}
		detail := providerFailureDetail(err, baseURL, protocol)
		_ = Audit(ctx, s.Store.DB(), actor, "service.test_failed", serviceID, "")
		return nil, New(502, "無法讀取供應商模型清單"+detail+"，請檢查網址、金鑰與伺服器網路；未送出推論請求。")
	}
	if kind != chatKind {
		elapsed := int(time.Since(start).Milliseconds())
		_ = Audit(ctx, s.Store.DB(), actor, "service.test", serviceID, "")
		return map[string]any{
			"ok": true, "message": "模型清單連線成功；轉錄推論請使用「測試轉錄」。",
			"latency_ms": elapsed,
		}, nil
	}
	provider := ai.Provider{
		APIKey: key, BaseURL: ai.OpenAIBase(baseURL, protocol), Model: model,
		Protocol: protocol, ModelIsExplicit: true,
		ServiceID: serviceID, ServiceName: name, KeyID: keyID,
	}
	reply, err := s.complete()(ctx, actor, "管理員對話模型測試",
		[]map[string]any{{"role": "user", "content": testCompletionPrompt}}, provider)
	if err != nil {
		_ = Audit(ctx, s.Store.DB(), actor, "service.test_failed", serviceID, "stage=inference")
		return nil, New(502, chatTestError(err))
	}
	text := strings.TrimSpace(reply)
	if text == "" {
		_ = Audit(ctx, s.Store.DB(), actor, "service.test_failed", serviceID, "stage=inference")
		return nil, New(502, "測試推論未取得模型回覆；未保存提示詞或供應商回應內容。")
	}
	text = truncateRunes(text, testCompletionReplyLimit)
	elapsed := int(time.Since(start).Milliseconds())
	_ = Audit(ctx, s.Store.DB(), actor, "service.test", serviceID,
		fmt.Sprintf("reply_chars=%d", len([]rune(text))))
	return map[string]any{
		"ok":         true,
		"message":    fmt.Sprintf("模型清單連線成功；已送出 %s 測試推論並取得回覆。", testCompletionPrompt),
		"latency_ms": elapsed, "reply": text,
	}, nil
}
