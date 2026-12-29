package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

// Transcription timeouts. A clip is a few minutes of speech, and a provider that
// has not answered by then is not going to; Muse's file endpoint is the slowest.
const (
	transcriptionTimeoutSeconds   = 120.0
	geminiTranscriptionTimeoutSec = 300.0
	metaTranscriptionTimeoutSecs  = 300.0
)

// geminiGateways remembers services that answered the OpenAI transcription
// endpoint with 404 but served the native Gemini API, so the clips that follow
// skip the endpoint that is not there.
var geminiGateways sync.Map

// TranscribeAudio sends one audio clip to the provider and returns its reply
// shaped like the verbose JSON an OpenAI endpoint produces. The dispatch queues
// on the model's pacing gate first, so a run of clips takes turns instead of
// hitting the provider as a burst.
type TranscriptionResponseObserver func(map[string]any)

func TranscribeAudio(ctx context.Context, client Doer, provider Provider, audioPath, language string) (map[string]any, error) {
	return TranscribeAudioWithObserver(ctx, client, provider, audioPath, language, nil)
}

// TranscribeAudioWithObserver reports MAI's decoded response before it is shaped
// into the common transcript format. Other providers leave the observer unused.
func TranscribeAudioWithObserver(ctx context.Context, client Doer, provider Provider, audioPath, language string,
	observer TranscriptionResponseObserver) (map[string]any, error) {
	if strings.TrimSpace(provider.APIKey) == "" {
		return nil, runtimeErrorf("%s", TranscriptionKeyHint)
	}
	key := provider.GateKey()
	if err := Limiter.Wait(ctx, key, provider.Limits); err != nil {
		return nil, err
	}
	reply, err := transcribeAudio(ctx, client, provider, audioPath, language, observer)
	if err == nil {
		Limiter.Observe(key, responseTokens(reply))
	}
	return reply, err
}

func transcribeAudio(ctx context.Context, client Doer, provider Provider, audioPath, language string,
	observer TranscriptionResponseObserver) (map[string]any, error) {
	baseURL := strings.TrimRight(provider.BaseURL, "/")
	if IsLocalMLX(provider.Model) {
		if !LocalMLXEndpoint(baseURL) {
			return nil, runtimeErrorf("MLX 轉錄只能使用本機、內網或 Tailscale 位址。")
		}
		// Do not follow a redirect or route private audio via HTTP_PROXY.
		if c, ok := client.(*http.Client); ok {
			private := *c
			private.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			private.Transport = &http.Transport{DisableKeepAlives: true}
			client = &private
		}
		return openAITranscribe(ctx, client, provider, baseURL, audioPath, language)
	}
	if TranscriptionProtocol(provider) == "meta" {
		return metaTranscribe(ctx, client, provider, audioPath, language)
	}
	if TranscriptionProtocol(provider) == "mai" {
		if strings.TrimSpace(provider.Model) == "" {
			// The model doubles as the deployment name: a service saved
			// without one resolves the endpoint family's default so the
			// request still names a model the API accepts.
			provider.Model = TranscriptionModelDefault(provider.BaseURL, provider.Protocol)
		}
		if IsMAIBatchModel(provider.Model) {
			return maiBatchTranscribe(ctx, client, provider, audioPath, language, observer)
		}
		return maiRealtimeTranscribe(ctx, provider, audioPath, language, observer)
	}
	if _, seen := geminiGateways.Load(baseURL); seen {
		return geminiTranscribe(ctx, client, GeminiTranscriptionProvider(provider), audioPath, language,
			[]string{GeminiGatewayRoot(baseURL)})
	}
	if TranscriptionProtocol(provider) == "gemini" {
		var roots []string
		if NormalizeProtocol(provider.Protocol) == "auto" && !IsGemini(baseURL) {
			// The address is the gateway's OpenAI layer, so the native API is
			// reached through its /v1beta root without trying /v1 first.
			roots = []string{GeminiGatewayRoot(baseURL)}
		}
		return geminiTranscribe(ctx, client, GeminiTranscriptionProvider(provider), audioPath, language, roots)
	}
	reply, err := openAITranscribe(ctx, client, provider, baseURL, audioPath, language)
	if err == nil {
		return reply, nil
	}
	if httpStatus(err) != http.StatusNotFound || NormalizeProtocol(provider.Protocol) != "auto" {
		return nil, err
	}
	// A 404 with an auto protocol may mean the address is a gateway that
	// speaks Gemini; the missing OpenAI endpoint is the error reported when
	// that guess fails too.
	fallback, fallbackErr := geminiTranscribe(ctx, client, GeminiTranscriptionProvider(provider), audioPath, language,
		[]string{GeminiGatewayRoot(baseURL)})
	if fallbackErr == nil {
		geminiGateways.Store(baseURL, true)
		return fallback, nil
	}
	return nil, errors.New(err.Error() + TranscriptionNotFoundHint)
}

// httpStatus is the provider's HTTP status for a failure, or 0 when no response
// arrived.
func httpStatus(err error) int {
	var coded interface{ HTTPStatus() int }
	if errors.As(err, &coded) {
		return coded.HTTPStatus()
	}
	return 0
}

// openAITranscribe posts the clip to an OpenAI-compatible transcription
// endpoint.
func openAITranscribe(ctx context.Context, client Doer, provider Provider, baseURL, audioPath, language string) (map[string]any, error) {
	suffix := strings.ToLower(filepath.Ext(audioPath))
	if _, ok := GeminiAudioTypes[suffix]; !ok {
		suffix = ".wav"
	}
	// Stream the clip straight into the multipart body: the buffer below is
	// the only in-memory copy, which the retry path rewinds and reuses.
	audio, err := os.Open(audioPath)
	if err != nil {
		return nil, requestErrorf("無法讀取音訊檔案。")
	}
	defer audio.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fields := [][2]string{
		{"model", provider.Model},
		{"response_format", "verbose_json"},
		{"timestamp_granularities[]", "segment"},
	}
	switch {
	case IsLocalMLX(provider.Model):
		fields = append(fields, [2]string{"transcript_mode", "verbatim"}, [2]string{"timestamp_granularities[]", "word"})
	case textOnlyModel(provider.Model):
		fields = [][2]string{{"model", provider.Model}, {"response_format", "json"}}
	case speakerModel(provider.Model):
		// It has a format of its own, and needs a rule for cutting longer audio.
		fields = [][2]string{{"model", provider.Model}, {"response_format", "diarized_json"}, {"chunking_strategy", "auto"}}
	}
	// NormalizeClip already consumes per-word timestamps. Keep other
	// compatible gateways on their existing segment-only request.
	if provider.Model == DefaultTranscriptionModel && baseURL == DefaultBaseURL {
		fields = append(fields, [2]string{"timestamp_granularities[]", "word"})
	}
	if language != "" {
		fields = append(fields, languageField(provider.Model, language))
		// Whisper treats this field as a writing sample. Avoid adding it
		// to auto-detection or to unrelated compatible endpoints.
		if provider.Model == DefaultTranscriptionModel {
			code, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(language), "_", "-"), "-")
			switch {
			case IsChineseLanguage(language):
				fields = append(fields, [2]string{"prompt", "這段錄音使用台灣繁體中文，依語意斷句，保留英文專有名詞與縮寫。短暫停頓後，說話的人接著把同一句話說完。講者改口時用破折號接續，軟體名稱、版本與指令按原音記錄。保留刻意重複、改口、否定、時間範圍與完整數值，不補寫前後句。"})
			case code == "en" || code == "english":
				fields = append(fields, [2]string{"prompt", "The speaker pauses, then continues the same sentence. Names, acronyms, numbers and units stay together. A pause alone does not end a thought. Keep contractions, product names, version numbers and commands intact. Mark a false start with an em dash. Preserve intentional repetition, corrections, negation, time qualifiers, code identifiers and language switches. Transcribe each spoken number only where it occurs."})
			}
		}
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return nil, requestErrorf("無法組裝轉錄請求。")
		}
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="file"; filename="speech`+suffix+`"`)
	header.Set("Content-Type", GeminiAudioTypes[suffix])
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	if _, err := io.Copy(part, audio); err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	if err := writer.Close(); err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/audio/transcriptions", &body)
	if err != nil {
		return nil, runtimeErrorf("轉錄服務位址無法解析。")
	}
	request.Header.Set("Authorization", "Bearer "+provider.APIKey)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := openWithRetry(client, request, transcriptionTimeoutSeconds, provider.Retry)
	if err != nil {
		return nil, err
	}
	reply, err := decodeTranscriptionReply(response.Body, "轉錄服務回應無法解析")
	if err == nil && IsLocalMLX(provider.Model) && (response.Status/100 != 2 || reply["transcript_mode"] != "verbatim") {
		return nil, runtimeErrorf("本機 MLX 服務未確認逐字轉錄模式。")
	}
	return reply, err
}

// textOnlyModel reports OpenAI's transcription models after whisper-1. They
// answer with text and refuse a request for timing.
func textOnlyModel(model string) bool {
	name := strings.ToLower(path.Base(strings.TrimSpace(model)))
	return strings.HasPrefix(name, "gpt-") && strings.Contains(name, "transcribe") && !speakerModel(name)
}

// speakerModel reports OpenAI's model that tells speakers apart.
func speakerModel(model string) bool {
	name := strings.ToLower(path.Base(strings.TrimSpace(model)))
	return strings.HasPrefix(name, "gpt-") && strings.Contains(name, "transcribe") && strings.Contains(name, "diarize")
}

// ReportsTimes tells whether a service says when its words or phrases were
// spoken. Without that, only the edges of a request place its text. Gemini Live
// may leave the times out.
func ReportsTimes(provider Provider) bool {
	if TranscriptionProtocol(provider) == "gemini" {
		model := GeminiTranscriptionProvider(provider).Model
		return strings.Contains(strings.ToLower(model), "transcribe") && !IsLiveModel(model)
	}
	return !textOnlyModel(provider.Model)
}

// languageField names the spoken language the way a model expects it:
// gpt-transcribe takes a list and knows the regional forms of Chinese.
func languageField(model, language string) [2]string {
	if !strings.HasPrefix(strings.ToLower(path.Base(strings.TrimSpace(model))), OpenAITextTranscriptionModel) {
		return [2]string{"language", language}
	}
	code, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(language), "_", "-"), "-")
	if IsChineseLanguage(language) {
		code = "zh-tw"
	}
	return [2]string{"languages[]", code}
}

// geminiTranscribe sends the clip inline to the native Gemini API. A speech
// clip is well below the inline request limit, so no upload step is needed.
func geminiTranscribe(ctx context.Context, client Doer, provider Provider, audioPath, language string, roots []string) (map[string]any, error) {
	if IsLiveModel(provider.Model) {
		return geminiLiveTranscribe(ctx, provider, audioPath, language, roots)
	}
	audio, err := os.ReadFile(audioPath)
	if err != nil {
		return nil, requestErrorf("無法讀取音訊檔案。")
	}
	content := map[string]any{
		"type":      "audio",
		"data":      base64.StdEncoding.EncodeToString(audio),
		"mime_type": GeminiAudioType(audioPath),
	}
	parts := []any{content}
	transcribing := strings.Contains(strings.ToLower(provider.Model), "transcribe")
	if !transcribing {
		// A general model reads audio through a prompt and answers with plain
		// text, so the clip becomes a single subtitle.
		parts = append([]any{map[string]any{
			"type": "text",
			"text": "逐字轉錄這段音訊，只回傳逐字稿文字。保留原語言、否定詞、數字與單位，不翻譯、不摘要、不臆測。先聽完整個子句再加標點，猶豫或換氣不代表句子結束，別拆開姓名、術語或片語。保留口語縮寫與改口後的說法，別把示範中的指令、錯誤訊息或版本號改寫成一般敘述。中文使用台灣繁體中文，依語意加標點，保留英文專有名詞與縮寫，不要在詞組中間換行。只轉錄本段可聽到的內容，保留刻意重複、自我修正、程式識別字、百分比與時間範圍，勿提前補寫或重複鄰段。整段都沒有人說話時，只回傳「[無語音]」。",
		}}, content)
	}
	payload := map[string]any{
		"model": provider.Model,
		// The Interactions API takes a list of steps. A bare content part is
		// legal, but gateways that forward only the step's text then drop the
		// audio, so the clip always travels inside a user_input step.
		"input": []any{map[string]any{"type": "user_input", "content": parts}},
	}
	if transcribing {
		transcription := map[string]any{
			"mode": map[string]any{
				"type":                    "verbatim",
				"timestamp_granularities": []any{"word"},
			},
		}
		if code := GeminiLanguageCode(language); code != "" {
			transcription["language_codes"] = []any{code}
		}
		payload["generation_config"] = map[string]any{"transcription_config": transcription}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	candidates := roots
	if len(candidates) == 0 {
		candidates = GeminiAPIRoots(provider.BaseURL)
	}
	var lastErr error
	for index, root := range candidates {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, root+"/interactions", bytes.NewReader(encoded))
		if err != nil {
			lastErr = runtimeErrorf("Gemini 轉錄服務位址無法解析。")
			continue
		}
		request.Header.Set("x-goog-api-key", provider.APIKey)
		request.Header.Set("Content-Type", "application/json")
		response, err := openWithRetry(client, request, geminiTranscriptionTimeoutSec, provider.Retry)
		if err != nil {
			lastErr = err
			if index+1 < len(candidates) && httpStatus(err) == http.StatusNotFound {
				continue
			}
			return nil, err
		}
		reply, err := decodeTranscriptionReply(response.Body, "Gemini API 回應無法解析")
		if err != nil {
			return nil, err
		}
		return GeminiTranscript(reply)
	}
	if lastErr == nil {
		lastErr = runtimeErrorf("Gemini 轉錄服務位址無法解析。")
	}
	return nil, lastErr
}

// maiBatchTranscribe sends one clip to the Fast Transcription API that serves
// the MAI batch models, asking for word-level timestamps and diarization: the
// phrases come back with real word times, speakers and the detected locale.
func maiBatchTranscribe(ctx context.Context, client Doer, provider Provider, audioPath, language string,
	observer TranscriptionResponseObserver) (map[string]any, error) {
	code := MAILanguageCode(language)
	if strings.TrimSpace(language) != "" && code == "" {
		return nil, runtimeErrorf("MAI 轉錄模型不支援語言「%s」；請改用自動偵測，或選擇模型支援的語言。", strings.TrimSpace(language))
	}
	definition := map[string]any{
		"enhancedMode": map[string]any{
			"enabled": true,
			"model":   strings.TrimSpace(provider.Model),
			"modelOptions": map[string]any{
				"timestamps": "word",
			},
		},
		"diarization": map[string]any{"enabled": true},
		// By default the service hides words it takes for profanity behind asterisks, in
		// Chinese everyday ones too. Subtitles say what was said.
		"profanityFilterMode": "None",
	}
	if code != "" {
		definition["locales"] = []any{code}
	}
	requestJSON, err := json.Marshal(definition)
	if err != nil {
		return nil, requestErrorf("無法組裝 MAI 轉錄請求。")
	}
	suffix := strings.ToLower(filepath.Ext(audioPath))
	if _, ok := GeminiAudioTypes[suffix]; !ok {
		suffix = ".wav"
	}
	audio, err := os.Open(audioPath)
	if err != nil {
		return nil, requestErrorf("無法讀取音訊檔案。")
	}
	defer audio.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="definition"`)
	header.Set("Content-Type", "application/json")
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, requestErrorf("無法組裝 MAI 轉錄請求。")
	}
	if _, err := part.Write(requestJSON); err != nil {
		return nil, requestErrorf("無法組裝 MAI 轉錄請求。")
	}
	audioHeader := make(textproto.MIMEHeader)
	audioHeader.Set("Content-Disposition", `form-data; name="audio"; filename="speech`+suffix+`"`)
	audioHeader.Set("Content-Type", GeminiAudioTypes[suffix])
	audioPart, err := writer.CreatePart(audioHeader)
	if err != nil {
		return nil, requestErrorf("無法組裝 MAI 轉錄請求。")
	}
	if _, err := io.Copy(audioPart, audio); err != nil {
		return nil, requestErrorf("無法組裝 MAI 轉錄請求。")
	}
	if err := writer.Close(); err != nil {
		return nil, requestErrorf("無法組裝 MAI 轉錄請求。")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, MAIBatchURL(provider.BaseURL), &body)
	if err != nil {
		return nil, runtimeErrorf("MAI 轉錄服務位址無法解析。")
	}
	request.Header.Set("Ocp-Apim-Subscription-Key", provider.APIKey)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := openWithRetry(client, request, MAIBatchTimeout, provider.Retry)
	if err != nil {
		return nil, err
	}
	reply, err := decodeTranscriptionReply(response.Body, "MAI 轉錄服務回應無法解析")
	if err != nil {
		return nil, err
	}
	if observer != nil {
		observer(reply)
	}
	return MAITranscript(reply)
}

// metaTranscribe sends one clip to Meta's Muse file transcription endpoint.
// DIARIZATION returns both model-side voice activity detection and speakers.
func metaTranscribe(ctx context.Context, client Doer, provider Provider, audioPath, language string) (map[string]any, error) {
	payload := map[string]any{
		"model":         provider.Model,
		"audioEncoding": "WAV",
		"mode":          "DIARIZATION",
	}
	if language != "" {
		name := MetaLanguageName(language)
		if name == "" {
			return nil, runtimeErrorf("Meta 轉錄模型不支援語言「%s」；請改用自動偵測，或選擇模型支援的語言。", language)
		}
		payload["languageBias"] = []any{name}
	}
	source, cleanup, err := metaAudio(ctx, audioPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	requestJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	requestHeader := make(textproto.MIMEHeader)
	requestHeader.Set("Content-Disposition", `form-data; name="request"`)
	requestHeader.Set("Content-Type", "application/json")
	part, err := writer.CreatePart(requestHeader)
	if err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	if _, err := part.Write(requestJSON); err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	audio, err := os.ReadFile(source)
	if err != nil {
		return nil, requestErrorf("無法讀取音訊檔案。")
	}
	audioHeader := make(textproto.MIMEHeader)
	audioHeader.Set("Content-Disposition", `form-data; name="audio"; filename="speech.wav"`)
	audioHeader.Set("Content-Type", "audio/wav")
	audioPart, err := writer.CreatePart(audioHeader)
	if err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	if _, err := audioPart.Write(audio); err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	if err := writer.Close(); err != nil {
		return nil, requestErrorf("無法組裝轉錄請求。")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, MetaTranscriptionURL(provider.BaseURL), &body)
	if err != nil {
		return nil, runtimeErrorf("Meta 轉錄服務位址無法解析。")
	}
	request.Header.Set("Authorization", "Bearer "+provider.APIKey)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := openWithRetry(client, request, metaTranscriptionTimeoutSecs, provider.Retry)
	if err != nil {
		return nil, err
	}
	reply, err := decodeTranscriptionReply(response.Body, "Meta 轉錄服務回應無法解析")
	if err != nil {
		return nil, err
	}
	return MetaTranscript(reply)
}

// metaAudio returns a WAV copy of the clip, transcoding with ffmpeg when the
// source is another container. Muse accepts WAV only.
func metaAudio(ctx context.Context, audioPath string) (string, func(), error) {
	noop := func() {}
	if strings.EqualFold(filepath.Ext(audioPath), ".wav") {
		return audioPath, noop, nil
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", noop, requestErrorf("Meta 轉錄服務只接受 WAV 音訊，且找不到 ffmpeg 可轉檔。")
	}
	temporary, err := os.CreateTemp("", "vidora-meta-*.wav")
	if err != nil {
		return "", noop, requestErrorf("無法建立暫存音訊檔。")
	}
	name := temporary.Name()
	_ = temporary.Close()
	cleanup := func() { _ = os.Remove(name) }
	command := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-i", audioPath, "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", name)
	output, err := command.CombinedOutput()
	if err != nil {
		cleanup()
		return "", noop, requestErrorf("FFmpeg 無法將音訊轉為 Meta 需要的 WAV：%s", tailText(string(output), 500))
	}
	return name, cleanup, nil
}

// tailText keeps the end of a command's output, which is where the reason for a
// failure is.
func tailText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[len(runes)-limit:])
}

// decodeTranscriptionReply parses a provider reply, keeping the message the
// operator sees free of whatever the service echoed back.
func decodeTranscriptionReply(body []byte, message string) (map[string]any, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return nil, runtimeErrorf("%s", message)
	}
	return decoded, nil
}
