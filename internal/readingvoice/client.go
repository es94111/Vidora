// Package readingvoice calls the speech providers for Vidora's reading documents.
package readingvoice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
)

const (
	OpenAI     = "openai"
	ElevenLabs = "elevenlabs"
	Gemini     = "gemini"

	MaxAudioBytes = 8 << 20
)

// speechTimeout bounds one synthesis; it is a var so tests can shrink it
// instead of waiting a minute to see the timeout classification.
var speechTimeout = 65 * time.Second

var (
	ErrUnavailable = errors.New("speech provider unavailable")
	ErrBusy        = errors.New("speech provider busy")
	ErrGeneration  = errors.New("speech generation failed")
	ErrVoice       = errors.New("speech voice unavailable")
)

var elevenLabsVoiceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// ValidElevenLabsVoiceID checks the shape of an already trimmed, case-sensitive ID.
func ValidElevenLabsVoiceID(voiceID string) bool { return elevenLabsVoiceID.MatchString(voiceID) }

type provider struct {
	label        string
	envKey       string
	model        string
	defaultVoice string
}

var providerNames = []string{OpenAI, ElevenLabs, Gemini}

// IsProvider reports whether name is one of the speech providers, so HTTP
// handlers and other callers share a single source of truth instead of
// repeating a provider whitelist.
func IsProvider(name string) bool {
	return slices.Contains(providerNames, name)
}

// DisplayName is the provider's human label, for admin records and other
// places that name the provider outside the settings panel.
func DisplayName(name string) string {
	switch name {
	case OpenAI:
		return "OpenAI"
	case ElevenLabs:
		return "ElevenLabs"
	case Gemini:
		return "Gemini"
	}
	return name
}

type Client struct {
	admin                    *admin.Service
	providers                map[string]provider
	http                     *http.Client
	slots                    chan struct{}
	elevenLabsDefaultInvalid bool
	// pcmToMP3 converts Gemini's raw PCM answer into MP3; it is a field so
	// tests can substitute a fake converter instead of requiring ffmpeg.
	pcmToMP3 func(ctx context.Context, pcm []byte) ([]byte, error)
}

func New(getenv func(string) string, management *admin.Service) *Client {
	option := func(name, fallback string) string {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			return value
		}
		return fallback
	}
	openAIModel := option("VIDORA_OPENAI_TTS_MODEL", "gpt-4o-mini-tts")
	openAIVoice := option("VIDORA_OPENAI_TTS_VOICE", "marin")
	if legacyOpenAIModel(openAIModel) && !containsVoice(openAIVoicesLegacy, openAIVoice) {
		openAIVoice = "alloy"
	}
	geminiVoice := option("VIDORA_GEMINI_TTS_VOICE", "Kore")
	if !containsVoice(geminiVoices, geminiVoice) {
		geminiVoice = "Kore"
	}
	elevenLabsDefault := option("VIDORA_ELEVENLABS_TTS_VOICE_ID", "")
	elevenLabsDefaultInvalid := elevenLabsDefault != "" && !ValidElevenLabsVoiceID(elevenLabsDefault)
	if elevenLabsDefaultInvalid {
		slog.Warn("ElevenLabs 預設音色 ID 格式不正確", "setting", "VIDORA_ELEVENLABS_TTS_VOICE_ID")
		elevenLabsDefault = ""
	}
	return &Client{
		admin:                    management,
		elevenLabsDefaultInvalid: elevenLabsDefaultInvalid,
		providers: map[string]provider{
			OpenAI: {
				label:  "OpenAI",
				envKey: option("VIDORA_OPENAI_TTS_API_KEY", ""),
				model:  openAIModel, defaultVoice: openAIVoice,
			},
			ElevenLabs: {
				label:        "ElevenLabs",
				envKey:       option("VIDORA_ELEVENLABS_TTS_API_KEY", ""),
				model:        option("VIDORA_ELEVENLABS_TTS_MODEL", "eleven_multilingual_v2"),
				defaultVoice: elevenLabsDefault,
			},
			Gemini: {
				label:        "Gemini",
				envKey:       option("VIDORA_GEMINI_TTS_API_KEY", ""),
				model:        option("VIDORA_GEMINI_TTS_MODEL", "gemini-2.5-flash-preview-tts"),
				defaultVoice: geminiVoice,
			},
		},
		pcmToMP3: ffmpegPCMToMP3,
		slots:    make(chan struct{}, 4),
		http: &http.Client{
			Timeout: speechTimeout,
			// Refuse redirects so a provider credential stays on its own host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) Providers(ctx context.Context) []string {
	available := make([]string, 0, len(c.providers))
	for _, name := range providerNames {
		if _, _, err := c.configuredProvider(ctx, name); err == nil {
			available = append(available, name)
		}
	}
	return available
}

func (c *Client) configuredProvider(ctx context.Context, name string) (provider, string, error) {
	p, ok := c.providers[name]
	if !ok {
		return provider{}, "", ErrUnavailable
	}
	key, _, err := c.resolveKey(ctx, name)
	if err != nil || key == "" {
		return provider{}, "", ErrUnavailable
	}
	return p, key, nil
}

// Result is one successful synthesis: the audio plus the attribution the
// admin log records. ReportedChars is the provider's own character count
// (ElevenLabs' character-cost header); providers that do not report one
// leave it nil — the caller's estimate is kept separately and the two are
// never substituted for each other.
type Result struct {
	Audio             []byte
	Voice             string
	Model             string
	ProviderRequestID string
	ReportedChars     *int64
	UpstreamStatus    int
	Duration          time.Duration
}

// SynthesisSettings describes the actual provider request without resolving
// credentials. Saved audio can therefore be identified while a key is missing.
type SynthesisSettings struct {
	Model, Voice, VoiceLabel, OutputProfile string
}

func (c *Client) ResolveSynthesis(name, voice string) (SynthesisSettings, error) {
	p, ok := c.providers[name]
	if !ok {
		return SynthesisSettings{}, c.fail(name, newFailure(CodeUnavailable, ErrUnavailable))
	}
	voice = strings.TrimSpace(voice)
	if voice == "" {
		voice = p.defaultVoice
	}
	resolved := SynthesisSettings{Model: p.model, Voice: voice, VoiceLabel: voice}
	switch name {
	case ElevenLabs:
		if voice == "" {
			return resolved, c.fail(name, newFailure(CodeVoiceRequired, ErrVoice))
		}
		if !ValidElevenLabsVoiceID(voice) {
			return resolved, c.fail(name, newFailure(CodeVoiceIDInvalid, ErrVoice))
		}
		resolved.OutputProfile = elevenLabsMP3
	case OpenAI:
		resolved.OutputProfile = openAIMP3
	case Gemini:
		resolved.OutputProfile = geminiMP3
	}
	if name != ElevenLabs {
		for _, option := range builtinVoices(name, p) {
			if option.ID == voice {
				resolved.VoiceLabel = option.Name
				return resolved, nil
			}
		}
		if voice != p.defaultVoice {
			return resolved, c.fail(name, newFailure(CodeVoiceUnavailable, ErrVoice))
		}
	}
	return resolved, nil
}

const (
	elevenLabsMP3 = "mp3_44100_128"
	openAIMP3     = "mp3"
	geminiMP3     = "pcm_s16le_24000_mono_to_mp3"
)

// modelOf is the configured model for a provider name, for failure records
// built before a provider could be resolved.
func (c *Client) modelOf(name string) string {
	if p, ok := c.providers[name]; ok {
		return p.model
	}
	return ""
}

// fail stamps the model onto a Failure before it leaves Synthesize.
func (c *Client) fail(name string, failure *Failure) *Failure {
	failure.Model = c.modelOf(name)
	return failure
}

// transportFailure classifies a failed HTTP round trip: the caller's own
// cancellation is returned untouched so the handler can tell a manual
// cancel from a failure, our deadline is a timeout, and anything else is a
// network failure.
func transportFailure(parent, ctx context.Context) error {
	if err := parent.Err(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return newFailure(CodeTimeout, ErrGeneration)
	}
	return newFailure(CodeNetwork, ErrGeneration)
}

func (c *Client) Synthesize(ctx context.Context, name, voice, text string) (*Result, error) {
	parent := ctx
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, speechTimeout)
	defer cancel()
	if name == ElevenLabs && voice != "" {
		voice = strings.TrimSpace(voice)
		if !ValidElevenLabsVoiceID(voice) {
			return nil, c.fail(name, newFailure(CodeVoiceIDInvalid, ErrVoice))
		}
	}
	p, key, err := c.configuredProvider(ctx, name)
	if err != nil {
		return nil, c.fail(name, newFailure(CodeUnavailable, ErrUnavailable))
	}
	if strings.TrimSpace(text) == "" || len(text) > maxPartBytes {
		failure := c.fail(name, newFailure(CodeModelParameter, ErrGeneration))
		failure.Message = "朗讀內容不合法或過長。"
		return nil, failure
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, c.fail(name, newFailure(CodeTimeout, ErrGeneration))
	}
	settings, err := c.ResolveSynthesis(name, voice)
	if err != nil {
		return nil, err
	}
	voice = settings.Voice
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		return nil, c.fail(name, newFailure(CodeServiceBusy, ErrBusy))
	}
	if name == Gemini {
		result, err := c.synthesizeGemini(ctx, parent, p, key, voice, text)
		if err != nil {
			if failure, ok := err.(*Failure); ok {
				return nil, c.fail(name, failure)
			}
			return nil, err
		}
		result.Duration = time.Since(started)
		return result, nil
	}
	endpoint := "https://api.openai.com/v1/audio/speech"
	payload := map[string]string{"input": text, "model": p.model, "voice": voice, "response_format": openAIMP3}
	if name == ElevenLabs {
		endpoint = "https://api.elevenlabs.io/v1/text-to-speech/" + voice + "?output_format=" + elevenLabsMP3
		payload = map[string]string{"text": text, "model_id": p.model}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, c.fail(name, newFailure(CodeUnknown, ErrGeneration))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, c.fail(name, newFailure(CodeUnknown, ErrGeneration))
	}
	request.Header.Set("Accept", "audio/mpeg")
	request.Header.Set("Content-Type", "application/json")
	if name == ElevenLabs {
		request.Header.Set("xi-api-key", key)
	} else {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	response, err := c.http.Do(request)
	if err != nil {
		failure := transportFailure(parent, ctx)
		if classified, ok := failure.(*Failure); ok {
			return nil, c.fail(name, classified)
		}
		return nil, failure
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// The body is read only to classify the failure; it is never stored
		// or returned, since provider errors echo credentials and text.
		errorBody, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
		return nil, c.fail(name, failureForStatus(name, response.StatusCode, errorBody, response.Header))
	}
	providerID := headerRequestID(response.Header, requestIDHeader(name))
	var reported *int64
	if name == ElevenLabs {
		reported = characterCost(response.Header)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxAudioBytes+1))
	if err != nil {
		// A read that dies mid-body because the caller went away or the
		// synthesis deadline hit is a cancellation/timeout, not malformed
		// audio: the provider may have sent perfectly good bytes we never
		// finished reading. Classifying it as invalid_audio would log a
		// phantom provider failure (and a service-error row) for what was
		// really a manual cancel.
		failure := transportFailure(parent, ctx)
		if classified, ok := failure.(*Failure); ok {
			classified.HTTPStatus = response.StatusCode
			classified.ProviderRequestID = providerID
			classified.ReportedChars = reported
			return nil, c.fail(name, classified)
		}
		return nil, failure
	}
	if len(data) > MaxAudioBytes || !isMP3(data) {
		failure := c.fail(name, newFailure(CodeInvalidAudio, ErrGeneration))
		failure.HTTPStatus = response.StatusCode
		failure.ProviderRequestID = providerID
		failure.ReportedChars = reported
		return nil, failure
	}
	result := &Result{
		Audio:          data,
		Voice:          voice,
		Model:          p.model,
		UpstreamStatus: response.StatusCode,
		Duration:       time.Since(started),
	}
	result.ProviderRequestID = providerID
	result.ReportedChars = reported
	return result, nil
}

func isMP3(data []byte) bool {
	return len(data) >= 4 && (string(data[:3]) == "ID3" ||
		(data[0] == 0xff && data[1]&0xe0 == 0xe0))
}

func containsVoice(voices []Voice, id string) bool {
	return slices.ContainsFunc(voices, func(voice Voice) bool { return voice.ID == id })
}
