package ai

import (
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Provider is one service endpoint: where requests go, which model runs and in
// which wire format. Protocol is empty when the address decides, which is what a
// saved "auto" setting means.
type Provider struct {
	APIKey   string
	BaseURL  string
	Model    string
	Protocol string
	// ModelIsExplicit records that an operator chose the model, so the Gemini
	// transcription fallback must not replace it.
	ModelIsExplicit bool
	// Attribution fields identify the managed service for usage accounting.
	ServiceID   string
	ServiceName string
	KeyID       string
	// Retry is the service's configured retry behaviour; nil keeps the
	// built-in retry ladder.
	Retry *RetryPolicy
	// Limits is the model's pacing budget; zero values mean no pacing.
	Limits ModelLimits
	// Fallbacks are the backup services tried, in order, when this service
	// cannot serve a call at all. The chain stays empty for environment
	// providers, whose settings belong to the deployment.
	Fallbacks []Provider
	// Peers are further Macs that run the same local model with the same key.
	Peers []string
	// Voters are the two local models that check the local main one, or
	// VotersOff. Empty leaves it to the Mac.
	Voters string
	// Effort is how hard a reasoning model thinks. Empty leaves it to the model.
	Effort string
}

// Chain is this provider followed by its backup services, the order a failing
// call walks: 主服務 first, then each 備援 in turn.
func (p Provider) Chain() []Provider {
	chain := make([]Provider, 0, 1+len(p.Fallbacks))
	chain = append(chain, p)
	chain = append(chain, p.Fallbacks...)
	return chain
}

// GateKey identifies the model pacing group: one managed service queues on its
// own, an environment provider queues by endpoint and model.
func (p Provider) GateKey() string {
	if p.ServiceID != "" {
		return "service:" + p.ServiceID
	}
	return "model:" + p.BaseURL + "|" + p.Model
}

// InContainer reports whether Vidora itself runs in a container rather than on
// the host. It is a variable so the golden tests pin the host behaviour.
var InContainer = detectContainer

var containerMarkers = []string{"docker", "containerd", "kubepods", "podman", "lxc"}

func detectContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	for _, name := range []string{"/proc/self/cgroup", "/proc/1/cgroup"} {
		content, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, marker := range containerMarkers {
			if strings.Contains(string(content), marker) {
				return true
			}
		}
	}
	return false
}

// LoopbackHost reports whether a host name or address reaches this machine only.
func LoopbackHost(host string) bool {
	host = strings.ToLower(strings.Trim(host, " \t\r\n"))
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if address := net.ParseIP(host); address != nil {
		return address.IsLoopback()
	}
	return false
}

// ReachableURL sends loopback addresses to the Docker host when Vidora is
// containerised. A service configured as http://127.0.0.1:<port>/v1 points at
// the container itself once Vidora is deployed in Docker, which makes every AI
// call fail although the provider runs fine on the host. Rewriting the host keeps
// the saved setting meaningful on the host and in the container.
func ReachableURL(value string) string {
	text := strings.Trim(value, " \t\r\n")
	if text == "" || !InContainer() {
		return value
	}
	parts := SplitURL(text)
	if !LoopbackHost(parts.Hostname()) {
		return value
	}
	netloc := DockerHostAlias
	if port := parts.Port(); port != 0 {
		netloc += ":" + strconv.Itoa(port)
	}
	parts.Netloc = netloc
	return parts.String()
}

// setting is the first non-empty value among the names, so the legacy keys keep
// working.
func setting(env map[string]string, names ...string) string {
	for _, name := range names {
		if value := strings.Trim(env[name], " \t\r\n"); value != "" {
			return value
		}
	}
	return ""
}

// environmentSettings reads the process environment into a plain map so the
// resolution below stays a total function.
func environmentSettings() map[string]string {
	settings := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, found := strings.Cut(entry, "=")
		if found {
			settings[name] = value
		}
	}
	return settings
}

// EnvironmentChatProvider is the legacy chat provider, without persisted
// administrator overrides.
func EnvironmentChatProvider(env map[string]string) Provider {
	protocol := NormalizeProtocol(setting(env, "VIDORA_CHAT_PROTOCOL"))
	baseURL := OpenAIBase(setting(env, "VIDORA_CHAT_BASE_URL", "OPENAI_BASE_URL"), protocol)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	model := setting(env, "VIDORA_CHAT_MODEL")
	if model == "" {
		model = ChatModelDefault(baseURL, protocol)
	}
	provider := Provider{
		APIKey:  setting(env, "VIDORA_CHAT_API_KEY", "OPENAI_API_KEY"),
		BaseURL: baseURL,
		Model:   model,
	}
	if protocol != "auto" {
		provider.Protocol = protocol
	}
	return provider
}

// LocalMLXModel identifies Vidora's private, verbatim-only Apple Silicon worker.
const LocalMLXModel = "mlx-community/cohere-transcribe-2.0-bf16"

// localMLXPrefix marks the worker's other models. Their public names could also be a
// cloud service's.
const localMLXPrefix = "mlx-local/"

// VotersOff is a service that uses its main local model alone.
const VotersOff = "off"

func IsLocalMLX(model string) bool {
	return model == LocalMLXModel || strings.HasPrefix(model, LocalMLXModel+"@") || strings.HasPrefix(model, localMLXPrefix)
}

// LocalMLXVoters reads the models that check the main one: two others of the same
// worker, VotersOff, or nothing.
func LocalMLXVoters(model, voters string) (string, bool) {
	voters = strings.TrimSpace(voters)
	if voters == "" || voters == VotersOff {
		return voters, true
	}
	names := strings.Split(voters, ",")
	if len(names) != 2 {
		return "", false
	}
	second, third := strings.TrimSpace(names[0]), strings.TrimSpace(names[1])
	return second + "," + third, IsLocalMLX(second) && IsLocalMLX(third) &&
		second != third && second != model && third != model
}

// LocalMLXEndpoint deliberately excludes public hosts, URLs with credentials
// and arbitrary DNS names. The worker accepts the same private address ranges.
func LocalMLXEndpoint(base string) bool {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" || host == "host.docker.internal" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(addr)
}

// EnvironmentTranscriptionProvider is the endpoint, key and model used for
// speech-to-text. Transcription follows the chat provider until it is pointed
// somewhere else: give it its own key or base URL to send audio to a second
// service. A Gemini address is transcribed by gemini-3.5-transcribe unless a
// model is chosen.
func EnvironmentTranscriptionProvider(env map[string]string) Provider {
	chat := EnvironmentChatProvider(env)
	ownBaseURL := strings.TrimRight(setting(env, "VIDORA_TRANSCRIPTION_BASE_URL"), "/")
	baseURL := ownBaseURL
	if baseURL == "" {
		baseURL = chat.BaseURL
	}
	protocol := NormalizeProtocol(setting(env, "VIDORA_TRANSCRIPTION_PROTOCOL"))
	if protocol == "auto" && ownBaseURL == "" {
		protocol = NormalizeProtocol(chat.Protocol)
	}
	apiKey := setting(env, "VIDORA_TRANSCRIPTION_API_KEY")
	if apiKey == "" {
		apiKey = chat.APIKey
	}
	model := setting(env, "VIDORA_TRANSCRIPTION_MODEL")
	if model == "" {
		model = TranscriptionModelDefault(baseURL, protocol)
	}
	if IsLocalMLX(model) {
		// Never reuse a chat key or a public chat address for this endpoint.
		return Provider{APIKey: setting(env, "VIDORA_TRANSCRIPTION_API_KEY"), BaseURL: ownBaseURL, Model: model, Protocol: "openai", Peers: LocalMLXPeers(env)}
	}
	provider := Provider{APIKey: apiKey, BaseURL: baseURL, Model: model}
	if protocol != "auto" {
		provider.Protocol = protocol
	}
	return provider
}

var visionDisabledValues = map[string]bool{"none": true, "off": true, "false": true, "0": true, "no": true}

// VisionAvailable reports whether the configured provider can look at a frame at
// all. A deployment that only has a text model can say so, so the viewer is told
// before sending instead of paying for a request that ignores the image.
func VisionAvailable(provider Provider, env map[string]string) bool {
	if provider.APIKey == "" {
		return false
	}
	return !visionDisabledValues[strings.ToLower(setting(env, "VIDORA_VISION_MODEL"))]
}

// HasAPIKey reports whether translation, summaries and Ask AI have a provider
// key anywhere in the chain: a keyed backup keeps the capability available
// while the primary service is unusable.
func HasAPIKey(provider Provider) bool {
	for _, candidate := range provider.Chain() {
		if candidate.APIKey != "" {
			return true
		}
	}
	return false
}

// TranscriptionProtocol is the format speech is sent in. Auto normally reads the
// address, but naming a Gemini, Muse or MAI model is the other sign that a proxy
// wants the native API.
func TranscriptionProtocol(provider Provider) string {
	switch NormalizeProtocol(provider.Protocol) {
	case "openai", "openai_compatible":
		return "openai"
	case "gemini":
		return "gemini"
	}
	if IsMeta(provider.BaseURL) {
		return "meta"
	}
	if IsMetaModel(provider.Model) && !IsGemini(provider.BaseURL) {
		return "meta"
	}
	if IsMAIModel(provider.Model) && !IsGemini(provider.BaseURL) && !IsMeta(provider.BaseURL) {
		return "mai"
	}
	if IsMAI(provider.BaseURL) && strings.TrimSpace(provider.Model) == "" {
		return "mai"
	}
	if IsGeminiModel(provider.Model) {
		return "gemini"
	}
	return ResolveProtocol(provider.BaseURL, provider.Protocol)
}

// GeminiTranscriptionProvider is the same service read as Gemini, with a model
// the native API can run. The OpenAI-compatible default is whisper-1, which a
// Gemini endpoint does not know; only the model is replaced, so the address and
// key stay.
func GeminiTranscriptionProvider(provider Provider) Provider {
	gemini := Provider{
		APIKey:  provider.APIKey,
		BaseURL: provider.BaseURL,
		Model:   provider.Model,
	}
	if !provider.ModelIsExplicit && !IsGeminiModel(gemini.Model) {
		gemini.Model = GeminiTranscriptionModel
	}
	return gemini
}

// MaxCorrectionPasses is the most proofreading rounds a job may ask for. It is
// also the deployment default, because a run ends by itself with the first round
// that finds nothing left to improve.
const MaxCorrectionPasses = 7

// CorrectionPasses is the highest number of AI proofreading rounds. An explicit
// job setting (nil when the job has none) wins; otherwise the environment pins
// the deployment default; every value is clamped to 0-7, where 0 disables the
// stage. A value that is not a number means the default.
func CorrectionPasses(env map[string]string, jobDefault any) int {
	if jobDefault == nil {
		jobDefault = strings.Trim(env["VIDORA_AI_CORRECTION_PASSES"], " \t\r\n")
	}
	value, ok := intValue(jobDefault)
	if !ok {
		return MaxCorrectionPasses
	}
	return clampInt(value, 0, MaxCorrectionPasses)
}

// intValue is Python's int(): floats truncate towards zero, booleans count as 0
// and 1, and text must be a decimal integer.
func intValue(value any) (int, bool) {
	switch typed := value.(type) {
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		return int(typed), true
	case json.Number:
		// Stored job parameters keep their numbers in this form.
		number, err := typed.Float64()
		return int(number), err == nil
	case string:
		parsed, err := strconv.Atoi(strings.Trim(typed, " \t\r\n"))
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
