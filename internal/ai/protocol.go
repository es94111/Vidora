package ai

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// The OpenAI defaults every provider setting falls back to.
const (
	DefaultBaseURL            = "https://api.openai.com/v1"
	DefaultChatModel          = "gpt-4o-mini"
	DefaultTranscriptionModel = "whisper-1"
	// OpenAITextTranscriptionModel answers with text only. Subtitles need the
	// timing whisper-1 reports, so it serves as the proofreader's second ear.
	OpenAITextTranscriptionModel = "gpt-transcribe"

	ChatKeyHint          = "VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY"
	TranscriptionKeyHint = "VIDORA_TRANSCRIPTION_API_KEY 或 OPENAI_API_KEY"
)

// Gemini and the OpenAI-compatible layer it serves.
const (
	GeminiHost               = "generativelanguage.googleapis.com"
	GeminiOpenAISuffix       = "/openai"
	GeminiBaseVersion        = "v1beta"
	GeminiChatModel          = "gemini-3.8-flash"
	GeminiTranscriptionModel = "gemini-3.5-transcribe"
	GeminiTimeout            = 300

	GeminiLiveModelMarker    = "-transcribe-live"
	GeminiLivePath           = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	GeminiLiveChunkBytes     = 3200
	GeminiLiveSetupTimeout   = 30
	GeminiLiveIdleSeconds    = 5.0
	GeminiLiveCollectSeconds = GeminiTimeout
)

// Meta's Model API, whose Muse models transcribe under /asr/transcribe.
const (
	MetaHost               = "api.meta.ai"
	MetaBaseVersion        = "v1"
	MetaASRPath            = "/asr/transcribe"
	MetaTranscriptionModel = "muse-voice-transcribe-1.0"
	MetaModelPrefix        = "muse-voice-transcribe"
	MetaTimeout            = 300
)

// Microsoft's MAI Realtime API: MAI-Transcribe-2-Streaming transcribes a
// WebSocket stream under /mai/v1/realtime in an OpenAI Realtime-like protocol.
// The batch MAI-Transcribe models answer the synchronous Fast Transcription
// API under /speechtotext/transcriptions:transcribe with word-level
// timestamps. The streaming name doubles as the Foundry deployment name.
const (
	MAIHost = "services.ai.azure.com"
	// MAISpeechHost is the {region}.api.cognitive.microsoft.com endpoint form,
	// the regional endpoint Microsoft documents for the Fast Transcription API
	// (and the endpoint the Azure portal and the speech quickstarts show).
	MAISpeechHost = "api.cognitive.microsoft.com"
	// MAICognitiveHost is the {resource}.cognitiveservices.azure.com resource
	// root, the other endpoint form the Fast Transcription API documents.
	MAICognitiveHost           = "cognitiveservices.azure.com"
	MAIModelMarker             = "mai-transcribe"
	MAIStreamingMarker         = "streaming"
	MAITranscriptionModel      = "MAI-Transcribe-2-Streaming"
	MAIBatchTranscriptionModel = "MAI-Transcribe-2"
	MAIRealtimeRoot            = "/mai/v1"
	MAIRealtimePath            = "/mai/v1/realtime"
	MAIRealtimeIntent          = "transcription"
	MAIChunkBytes              = 3200 // 100 ms of 16 kHz mono PCM16.
	MAISetupTimeout            = 30
	MAIIdleSeconds             = 5.0
	MAICollectSeconds          = 300

	MAIBatchPath       = "/speechtotext/transcriptions:transcribe"
	MAIBatchAPIVersion = "2025-10-15"
	MAIBatchTimeout    = 300

	// MAINewerTranscriptionModel is the other model the Fast Transcription API
	// serves. Microsoft withdrew MAI-Transcribe-1.5, which also refused the word
	// timestamps and diarization every request asks for.
	MAINewerTranscriptionModel = "MAI-Transcribe-2.5"
)

// Timeouts and retry policy.
const (
	ChatTimeout            = 300
	RetryAfterLimitSeconds = 60
)

// NetworkRetryDelays retries only failures where no byte left, so a call is
// never repeated twice on the provider's side.
var NetworkRetryDelays = []int{2, 5}

// HTTPRetryCodes are the statuses retried automatically. Keep this list narrow
// to avoid repeating requests that a provider may already have processed.
var HTTPRetryCodes = []int{408, 429, 503}

// HTTPRetryDelays are the waits for those statuses.
var HTTPRetryDelays = []int{5, 15, 30, 60}

// Gemini segment shaping: how live transcription is cut into subtitle cues.
const (
	GeminiSegmentGapSeconds   = 0.8
	GeminiSegmentMaxSeconds   = 5.0
	GeminiSegmentTargetWidth  = 52
	GeminiSegmentMaxWidth     = 68
	GeminiSegmentBreakChars   = ".,;:!?…，、；：？！。"
	GeminiSegmentBreaksSorted = "!,.:;?…、。！，：；？"
)

// MAI commit policy: the audio buffer is committed at a pause, which never drops
// any of it, so each completed transcript covers one natural
// utterance and its voiced span gives the cue times. A run without pauses is
// committed on a bound instead of drifting for a whole clip.
const (
	MAISilencePeak          = 519 // -36 dBFS, the loudest a pause may be
	MAIQuietestPeak         = 16  // -66 dBFS, dither rather than a voice
	MAICommitSilenceSeconds = 0.45
	MAICommitMaxSeconds     = 8.0
)

// DockerHostAlias replaces a loopback host when Vidora itself is containerised.
const DockerHostAlias = "host.docker.internal"

// Operator-facing explanations. They name the failure without repeating what the
// provider answered, which may echo the prompt or the key.
const (
	AuthFailureHint = "請確認 API Key 有效且屬於此端點，並在 AI 服務設定中選擇正確的 API 格式。"
	RateLimitHint   = "請求速率或配額受限；請稍後再試，或降低同時處理的工作數量。"
	UnavailableHint = "AI 服務暫時無法處理請求；請稍後再試。"

	TranscriptionNotFoundHint = "找不到轉錄端點 /audio/transcriptions；若這是 Gemini 或其代理，" +
		"請把 API 格式設為 gemini（Gemini 位址通常以 /v1beta 結尾），或改用支援 OpenAI 轉錄的服務。"
	MissingAudioHint = "Gemini 轉錄服務沒有收到音訊，只回覆要求提供音訊；" +
		"請確認此端點與模型支援 Interactions API 的內嵌音訊輸入。"
)

// Prompt budgets: replies and transcripts are cut down before a request so a
// clip or a long recording cannot exceed a model's context.
const (
	TranslationRawLimit   = 8000
	TranslationIDLimit    = 20
	TranslationRetryLimit = 2

	SearchQueryLimit = 200
	TranscriptBudget = 60000
	ChunkBudget      = 48000
	ChunkMinShare    = 0.25
)

// Protocols lists the values a saved protocol setting may hold.
var Protocols = []string{"auto", "openai", "gemini", "openai_compatible"}

// GeminiAudioTypes is the MIME type of an audio clip by extension.
var GeminiAudioTypes = map[string]string{
	".wav":  "audio/wav",
	".mp3":  "audio/mp3",
	".aiff": "audio/aiff",
	".aac":  "audio/aac",
	".ogg":  "audio/ogg",
	".flac": "audio/flac",
	".m4a":  "audio/m4a",
	".opus": "audio/opus",
	".webm": "audio/webm",
}

// GeminiLanguageCodes maps the catalogue's ISO 639-1 code to the BCP-47 tag the
// transcribe model expects.
var GeminiLanguageCodes = map[string]string{
	"ar": "ar-EG", "cs": "cs-CZ", "da": "da-DK", "de": "de-DE", "el": "el-GR",
	"en": "en-US", "es": "es-ES", "fi": "fi-FI", "fr": "fr-FR", "he": "he-IL",
	"hi": "hi-IN", "hu": "hu-HU", "id": "id-ID", "it": "it-IT", "ja": "ja-JP",
	"ko": "ko-KR", "ms": "ms-MY", "nb": "nb-NO", "nl": "nl-NL", "no": "nb-NO",
	"pl": "pl-PL", "pt": "pt-PT", "ro": "ro-RO", "ru": "ru-RU", "sv": "sv-SE",
	"th": "th-TH", "tl": "fil-PH", "tr": "tr-TR", "uk": "uk-UA", "vi": "vi-VN",
	"zh": "cmn-Hans-CN",
}

// MetaLanguageNames maps a catalogue code to the English name Muse accepts in
// languageBias.
var MetaLanguageNames = map[string]string{
	"ar": "Arabic", "bn": "Bengali", "de": "German", "en": "English",
	"es": "Spanish", "fr": "French", "he": "Hebrew", "hi": "Hindi",
	"id": "Indonesian", "it": "Italian", "ja": "Japanese", "kn": "Kannada",
	"ko": "Korean", "mr": "Marathi", "ms": "Malay", "nl": "Dutch",
	"pl": "Polish", "pt": "Portuguese", "ta": "Tamil", "te": "Telugu",
	"th": "Thai", "tl": "Tagalog", "tr": "Turkish", "vi": "Vietnamese",
	"zh": "Mandarin Chinese",
}

// MAILanguageCodes maps a catalogue or provider language code to the code the
// MAI transcription model accepts; the aliases keep the catalogue's spellings
// working (Filipino is fil, Norwegian is nb).
var MAILanguageCodes = map[string]string{
	"af": "af", "ar": "ar", "as": "as", "az": "az", "bg": "bg", "bn": "bn",
	"bs": "bs", "ca": "ca", "cs": "cs", "da": "da", "de": "de", "el": "el",
	"en": "en", "es": "es", "et": "et", "fa": "fa", "fi": "fi", "fil": "fil",
	"fr": "fr", "gl": "gl", "gu": "gu", "he": "he", "hi": "hi", "hu": "hu",
	"hy": "hy", "id": "id", "is": "is", "it": "it", "ja": "ja", "kk": "kk",
	"kn": "kn", "ko": "ko", "lt": "lt", "lv": "lv", "mk": "mk", "ml": "ml",
	"mr": "mr", "ms": "ms", "nb": "nb", "ne": "ne", "nl": "nl", "no": "nb",
	"or": "or", "pa": "pa", "pl": "pl", "pt": "pt", "ro": "ro", "ru": "ru",
	"sk": "sk", "sl": "sl", "sv": "sv", "sw": "sw", "ta": "ta", "te": "te",
	"th": "th", "tl": "fil", "tr": "tr", "uk": "uk", "ur": "ur", "vi": "vi",
	"yue": "yue", "zh": "zh",
}

var (
	geminiModelPrefixes = []string{"gemini", "gemma", "models/gemini", "models/gemma"}
	versionSegment      = regexp.MustCompile(`^v[0-9]+[a-z]*$`)
)

// NormalizeProtocol returns a known protocol name, with anything else read as
// auto.
func NormalizeProtocol(value string) string {
	lowered := strings.ToLower(strings.Trim(value, " \t\r\n"))
	for _, known := range Protocols {
		if lowered == known {
			return lowered
		}
	}
	return "auto"
}

// ResolveProtocol is the wire format a provider is called with: gemini or
// openai. OpenAI-compatible services share the OpenAI format; only auto looks at
// the address.
func ResolveProtocol(baseURL, protocol string) string {
	switch NormalizeProtocol(protocol) {
	case "gemini":
		return "gemini"
	case "openai", "openai_compatible":
		return "openai"
	}
	if IsGemini(baseURL) {
		return "gemini"
	}
	return "openai"
}

// IsGemini reports whether an address points at the Gemini API.
func IsGemini(baseURL string) bool {
	host := SplitURL(baseURL).Hostname()
	return host == GeminiHost || strings.HasSuffix(host, "."+GeminiHost)
}

// IsOpenAI reports whether an address is OpenAI's own API rather than one that
// merely speaks its format.
func IsOpenAI(baseURL string) bool {
	return SplitURL(baseURL).Hostname() == SplitURL(DefaultBaseURL).Hostname()
}

// IsMeta reports whether an address points at Meta's Model API.
func IsMeta(baseURL string) bool {
	host := SplitURL(baseURL).Hostname()
	return host == MetaHost || strings.HasSuffix(host, "."+MetaHost)
}

// IsMAI reports whether an address points at a Microsoft Foundry or Azure
// Speech resource: Foundry resource roots (services.ai.azure.com), the
// regional {region}.api.cognitive.microsoft.com endpoints and the
// {resource}.cognitiveservices.azure.com resource roots. These are the endpoint
// forms Microsoft documents for the MAI transcription models and the Fast
// Transcription API behind them, so they take the MAI wire formats instead of
// the OpenAI ones.
func IsMAI(baseURL string) bool {
	host := SplitURL(baseURL).Hostname()
	return IsMAIRealtime(baseURL) ||
		host == MAISpeechHost || strings.HasSuffix(host, "."+MAISpeechHost) ||
		host == MAICognitiveHost || strings.HasSuffix(host, "."+MAICognitiveHost)
}

// IsMAIRealtime reports whether an address is a Foundry resource root
// (services.ai.azure.com), where the MAI Realtime API is documented and the
// streaming model is served. The regional and cognitive-services endpoint
// forms default to the batch Fast Transcription model instead.
func IsMAIRealtime(baseURL string) bool {
	host := SplitURL(baseURL).Hostname()
	return host == MAIHost || strings.HasSuffix(host, "."+MAIHost)
}

// IsGeminiModel reports whether a model name is only served by the native Gemini
// API; a proxy address says nothing about its format, so the name is the other
// sign that the native API is wanted.
func IsGeminiModel(model string) bool {
	name := strings.ToLower(strings.Trim(model, " \t\r\n"))
	for _, prefix := range geminiModelPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// IsMetaModel reports whether a model name belongs to Meta's Muse family.
func IsMetaModel(model string) bool {
	name := strings.ToLower(strings.Trim(model, " \t\r\n"))
	name = strings.TrimPrefix(name, "models/")
	return strings.HasPrefix(name, MetaModelPrefix)
}

// IsMAIModel reports whether a model name belongs to Microsoft's MAI
// transcription family: the streaming model or the batch Fast Transcription
// models. The name is also the Foundry deployment name, so a deployment keeps
// these words for the format to be recognised behind a proxy.
func IsMAIModel(model string) bool {
	name := strings.ToLower(strings.Trim(model, " \t\r\n"))
	name = strings.TrimPrefix(name, "models/")
	return strings.Contains(name, MAIModelMarker)
}

// IsMAIStreamingModel reports whether a model name is the Realtime streaming
// variant (MAI-Transcribe-2-Streaming), whose WebSocket events carry no
// timestamps.
func IsMAIStreamingModel(model string) bool {
	name := strings.ToLower(strings.Trim(model, " \t\r\n"))
	name = strings.TrimPrefix(name, "models/")
	return strings.Contains(name, MAIModelMarker) && strings.Contains(name, MAIStreamingMarker)
}

// IsMAIBatchModel reports whether a model name is one of the Fast
// Transcription models (MAI-Transcribe-2, MAI-Transcribe-2.5), which answer
// one-shot with real word-level timestamps and diarization.
func IsMAIBatchModel(model string) bool {
	return IsMAIModel(model) && !IsMAIStreamingModel(model)
}

// IsLiveModel reports whether a Gemini model is the Live API streaming
// transcription variant.
func IsLiveModel(model string) bool {
	name := strings.ToLower(strings.Trim(model, " \t\r\n"))
	name = strings.TrimPrefix(name, "models/")
	return strings.Contains(name, GeminiLiveModelMarker)
}

// MetaTranscriptionURL is the file transcription endpoint behind a Meta (or
// Meta-proxying) address.
func MetaTranscriptionURL(baseURL string) string {
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = "https://" + MetaHost + "/" + MetaBaseVersion
	}
	if strings.HasSuffix(base, MetaASRPath) {
		return base
	}
	parts := SplitURL(base)
	address := strings.TrimRight(parts.Path, "/")
	switch {
	case address == "":
		address = "/" + MetaBaseVersion
	case strings.HasSuffix(address, "/asr"):
		address += "/transcribe"
	case strings.HasSuffix(address, MetaASRPath):
		// Already the endpoint; kept as it is.
	case !strings.HasSuffix(address, "/"+MetaBaseVersion):
		// A proxy may keep the version in front of its own prefix, but a bare
		// origin needs /v1; appending the version is the only unambiguous form.
		address += "/" + MetaBaseVersion
	}
	parts.Path = address
	parts.Fragment = ""
	if !strings.HasSuffix(address, MetaASRPath) {
		parts.Path = address + MetaASRPath
	}
	return parts.String()
}

// MAILanguageCode is the code the MAI transcription model accepts for a
// catalogue language. An empty result means the model does not support it; the
// caller decides whether that is an error or detection should be left on.
func MAILanguageCode(language string) string {
	value := strings.Trim(language, " \t\r\n")
	if value == "" {
		return ""
	}
	code := strings.ToLower(strings.SplitN(strings.ReplaceAll(value, "_", "-"), "-", 2)[0])
	return MAILanguageCodes[code]
}

// MAIBatchURL is the file transcription endpoint behind a resource address:
// the synchronous Fast Transcription API the MAI batch models answer.
func MAIBatchURL(baseURL string) string {
	if strings.TrimRight(baseURL, " \t\r\n/") == "" {
		return ""
	}
	parts := SplitURL(ReachableURL(baseURL))
	address := strings.TrimRight(parts.Path, "/")
	address = strings.TrimSuffix(address, MAIBatchPath)
	if strings.HasSuffix(address, "/speechtotext") {
		address += "/transcriptions:transcribe"
	} else {
		address += MAIBatchPath
	}
	parts.Path = address
	parts.Query = "api-version=" + MAIBatchAPIVersion
	parts.Fragment = ""
	return parts.String()
}

// MetaLanguageName is the English language name Muse accepts in languageBias. An
// empty result means the catalogue language is not one of Muse's supported
// languages; the caller decides whether that is an error or detection should be
// left on.
func MetaLanguageName(language string) string {
	value := strings.Trim(language, " \t\r\n")
	if value == "" {
		return ""
	}
	code := strings.ToLower(strings.SplitN(strings.ReplaceAll(value, "_", "-"), "-", 2)[0])
	return MetaLanguageNames[code]
}

// GeminiLanguageCode is the BCP-47 code the transcribe model expects.
func GeminiLanguageCode(language string) string {
	value := strings.Trim(language, " \t\r\n")
	if value == "" {
		return ""
	}
	if strings.Contains(value, "-") {
		return value
	}
	if code, known := GeminiLanguageCodes[strings.ToLower(value)]; known {
		return code
	}
	return value
}

// LanguageFromTag is the provider language code behind a BCP-47 tag the Live API
// reported.
func LanguageFromTag(tag string) string {
	value := strings.Trim(tag, " \t\r\n")
	if value == "" {
		return ""
	}
	for code, bcp := range GeminiLanguageCodes {
		if strings.EqualFold(bcp, value) {
			return code
		}
	}
	return strings.ToLower(strings.SplitN(strings.ReplaceAll(value, "_", "-"), "-", 2)[0])
}

// GeminiAudioType is the MIME type of a clip; Vidora prepares WAV unless told
// otherwise.
func GeminiAudioType(audioPath string) string {
	extension := strings.ToLower(path.Ext(audioPath))
	if known, present := GeminiAudioTypes[extension]; present {
		return known
	}
	return "audio/wav"
}

// OpenAIBase is the OpenAI-compatible root of a provider. Gemini serves one under
// /openai, so a Gemini service is pointed at that layer; without it every chat
// request would answer 404.
func OpenAIBase(baseURL, protocol string) string {
	base := strings.TrimRight(baseURL, "/")
	if base == "" || ResolveProtocol(base, protocol) != "gemini" {
		return base
	}
	parts := SplitURL(base)
	address := strings.TrimRight(parts.Path, "/")
	if strings.HasSuffix(address, GeminiOpenAISuffix) {
		return base
	}
	if address == "" {
		address = "/" + GeminiBaseVersion
	}
	parts.Path = address + GeminiOpenAISuffix
	parts.Query = ""
	parts.Fragment = ""
	return parts.String()
}

// TranscriptionModelDefault is the model a transcription endpoint is called with
// when none was chosen. Gemini, Meta and Microsoft Foundry transcribe with
// models of their own instead of whisper-1.
func TranscriptionModelDefault(baseURL, protocol string) string {
	switch NormalizeProtocol(protocol) {
	case "gemini":
		return GeminiTranscriptionModel
	case "openai", "openai_compatible":
		return DefaultTranscriptionModel
	}
	if IsMeta(baseURL) {
		return MetaTranscriptionModel
	}
	if IsMAI(baseURL) {
		if IsMAIRealtime(baseURL) {
			return MAITranscriptionModel
		}
		// The Fast Transcription endpoint families answer the batch model,
		// whose phrases carry real word-level timestamps for captions.
		return MAIBatchTranscriptionModel
	}
	if ResolveProtocol(baseURL, protocol) == "gemini" {
		return GeminiTranscriptionModel
	}
	return DefaultTranscriptionModel
}

// SecondTranscriptionModel names another model the same service has for speech,
// or "" when none is known. Two models rarely mishear the same word, which is what
// proofreading compares them for; the second one needs to report no timing.
func SecondTranscriptionModel(provider Provider) string {
	model := strings.ToLower(path.Base(strings.TrimSpace(provider.Model)))
	switch {
	case IsGemini(provider.BaseURL):
		if strings.Contains(model, "transcribe") {
			return GeminiChatModel
		}
		return GeminiTranscriptionModel
	case IsMAI(provider.BaseURL) && IsMAIBatchModel(model):
		if model == strings.ToLower(MAINewerTranscriptionModel) {
			return MAIBatchTranscriptionModel
		}
		return MAINewerTranscriptionModel
	case IsOpenAI(provider.BaseURL) && model != OpenAITextTranscriptionModel:
		return OpenAITextTranscriptionModel
	}
	return ""
}

// ChatModelDefault is the chat model for an endpoint; Gemini only answers its own
// model names on the compatible layer.
func ChatModelDefault(baseURL, protocol string) string {
	if ResolveProtocol(baseURL, protocol) == "gemini" {
		return GeminiChatModel
	}
	return DefaultChatModel
}

// GeminiRoot is the native Gemini root behind an address that may carry /openai.
func GeminiRoot(baseURL string) string {
	parts := SplitURL(strings.TrimRight(ReachableURL(baseURL), "/"))
	address := strings.TrimRight(parts.Path, "/")
	address = strings.TrimSuffix(address, GeminiOpenAISuffix)
	version := ""
	if address != "" {
		if index := strings.LastIndexByte(address, '/'); index >= 0 {
			version = address[index+1:]
		} else {
			version = address
		}
	}
	if !versionSegment.MatchString(version) {
		version = GeminiBaseVersion
	}
	if address == "" {
		address = "/" + version
	}
	return parts.Origin() + address
}

// GeminiGatewayRoot is the native Gemini root of a gateway addressed by its
// OpenAI layer. A gateway keeps /v1 for the compatible layer and serves Gemini
// under /v1beta, so a version segment in the address is replaced, not reused.
func GeminiGatewayRoot(baseURL string) string {
	parts := SplitURL(strings.TrimRight(ReachableURL(baseURL), "/"))
	address := strings.TrimRight(parts.Path, "/")
	address = strings.TrimSuffix(address, GeminiOpenAISuffix)
	head, last := "", address
	if index := strings.LastIndexByte(address, '/'); index >= 0 {
		head, last = address[:index], address[index+1:]
	}
	prefix := address
	if versionSegment.MatchString(last) {
		prefix = head
	}
	return parts.Origin() + strings.TrimRight(prefix, "/") + "/" + GeminiBaseVersion
}

// GeminiAPIRoots is where a Gemini service may answer, with a gateway root as the
// second try.
func GeminiAPIRoots(baseURL string) []string {
	roots := []string{GeminiRoot(baseURL)}
	if !IsGemini(baseURL) {
		gateway := GeminiGatewayRoot(baseURL)
		if strings.TrimRight(gateway, "/") != strings.TrimRight(roots[0], "/") {
			roots = append(roots, gateway)
		}
	}
	return roots
}

// GeminiLiveURLs are the WebSocket candidates for the native roots, key kept in
// the query string. The documented endpoint has no /v1beta prefix, but a proxy
// may mount the whole native API under one, so that mount is tried first when
// there is one.
func GeminiLiveURLs(roots []string, apiKey string) []string {
	urls := make([]string, 0, len(roots))
	query := url.Values{"key": {apiKey}}.Encode()
	for _, root := range roots {
		parts := SplitURL(strings.TrimRight(root, "/"))
		scheme := "ws"
		if parts.Scheme == "https" {
			scheme = "wss"
		}
		paths := []string{GeminiLivePath}
		if mount := strings.TrimRight(parts.Path, "/"); mount != "" && mount != "/"+GeminiBaseVersion {
			paths = append([]string{mount + GeminiLivePath}, paths...)
		}
		for _, candidate := range paths {
			candidateURL := scheme + "://" + parts.Netloc + candidate + "?" + query
			if !containsString(urls, candidateURL) {
				urls = append(urls, candidateURL)
			}
		}
	}
	return urls
}

// MAIRealtimeURLs are the WebSocket candidates behind a resource address, with
// the transcription intent kept in the query string. A proxy may mount the API
// under a prefix, so a mounted candidate comes first and the documented root
// path is the second try.
func MAIRealtimeURLs(baseURL string) []string {
	if strings.TrimRight(baseURL, " \t\r\n/") == "" {
		return []string{}
	}
	parts := SplitURL(ReachableURL(baseURL))
	scheme := "ws"
	if parts.Scheme == "https" || parts.Scheme == "wss" {
		scheme = "wss"
	}
	address := strings.TrimRight(parts.Path, "/")
	address = strings.TrimSuffix(address, MAIRealtimePath)
	address = strings.TrimSuffix(address, MAIRealtimeRoot)
	query := url.Values{"intent": {MAIRealtimeIntent}}.Encode()
	urls := []string{}
	if mount := strings.TrimRight(address, "/"); mount != "" {
		urls = append(urls, scheme+"://"+parts.Netloc+mount+MAIRealtimePath+"?"+query)
	}
	root := scheme + "://" + parts.Netloc + MAIRealtimePath + "?" + query
	if !containsString(urls, root) {
		urls = append(urls, root)
	}
	return urls
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// GeminiLiveTranscriptionModel names the Live API transcription model for a
// configured model, keeping an explicit Live choice and otherwise switching to
// the streaming variant of the transcribe model.
func GeminiLiveTranscriptionModel(model string) string {
	if IsLiveModel(model) {
		return model
	}
	return GeminiTranscriptionModel + GeminiLiveModelMarker
}
