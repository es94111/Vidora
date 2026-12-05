// Package readingvoice calls the speech providers for Vidora's reading documents.
package readingvoice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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

	maxAudioBytes = 8 << 20
	speechTimeout = 65 * time.Second
)

var (
	ErrUnavailable  = errors.New("speech provider unavailable")
	ErrBusy         = errors.New("speech provider busy")
	ErrGeneration   = errors.New("speech generation failed")
	ErrVoice        = errors.New("speech voice unavailable")
	ErrCatalog      = errors.New("speech voice catalog unavailable")
	ErrEmptyCatalog = errors.New("speech voice catalog is empty")
)

var elevenLabsVoiceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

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

type Client struct {
	admin       *admin.Service
	providers   map[string]provider
	http        *http.Client
	slots       chan struct{}
	catalogSlot chan struct{}
	eleven      cachedVoices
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
	return &Client{
		admin: management,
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
				defaultVoice: option("VIDORA_ELEVENLABS_TTS_VOICE_ID", ""),
			},
			Gemini: {
				label:        "Gemini",
				envKey:       option("VIDORA_GEMINI_TTS_API_KEY", ""),
				model:        option("VIDORA_GEMINI_TTS_MODEL", "gemini-2.5-flash-preview-tts"),
				defaultVoice: geminiVoice,
			},
		},
		pcmToMP3:    ffmpegPCMToMP3,
		slots:       make(chan struct{}, 4),
		catalogSlot: make(chan struct{}, 1),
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
	if !ok || (name == ElevenLabs && !validElevenLabsDefault(p.defaultVoice)) {
		return provider{}, "", ErrUnavailable
	}
	key, _, err := c.resolveKey(ctx, name)
	if err != nil || key == "" {
		return provider{}, "", ErrUnavailable
	}
	return p, key, nil
}

func (c *Client) Synthesize(ctx context.Context, name, voice, text string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, speechTimeout)
	defer cancel()
	p, key, err := c.configuredProvider(ctx, name)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" || len(text) > maxPartBytes {
		return nil, ErrGeneration
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if voice == "" {
		voice = p.defaultVoice
	}
	if resolved, err := c.resolveVoice(ctx, name, p, key, voice); err != nil {
		return nil, err
	} else {
		voice = resolved
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		return nil, ErrBusy
	}
	if name == Gemini {
		return c.synthesizeGemini(ctx, p, key, voice, text)
	}
	endpoint := "https://api.openai.com/v1/audio/speech"
	payload := map[string]string{"input": text, "model": p.model, "voice": voice, "response_format": "mp3"}
	if name == ElevenLabs {
		endpoint = "https://api.elevenlabs.io/v1/text-to-speech/" + voice + "?output_format=mp3_44100_128"
		payload = map[string]string{"text": text, "model_id": p.model}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrGeneration
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, ErrGeneration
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
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrGeneration
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, ErrBusy
	case http.StatusBadRequest, http.StatusNotFound:
		// ElevenLabs rejects an unusable voice ID (unknown, removed, or not
		// shared with this account) with 400/404; surface that as a voice
		// problem so the listener can pick another voice.
		if name == ElevenLabs {
			return nil, ErrVoice
		}
		return nil, ErrGeneration
	default:
		// Provider errors may contain private text or credentials.
		return nil, ErrGeneration
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAudioBytes+1))
	if err != nil || len(data) > maxAudioBytes || !isMP3(data) {
		return nil, ErrGeneration
	}
	return data, nil
}

// resolveVoice validates the requested voice for a provider and resolves an
// empty request to the provider default or the first catalog voice.
func (c *Client) resolveVoice(ctx context.Context, name string, p provider, key, voice string) (string, error) {
	switch {
	case voice != "" && voice == p.defaultVoice:
		return voice, nil
	case name == ElevenLabs && voice != "":
		// A custom ElevenLabs voice ID (for example a Voice Library voice
		// shared with this account) is not in the account catalog, so a
		// well-formed ID is tried directly instead of being rejected for
		// missing catalog membership; a catalog outage must not block it
		// either. ElevenLabs answers an unusable ID with 400/404, which
		// Synthesize maps to ErrVoice.
		if !elevenLabsVoiceID.MatchString(voice) {
			return "", ErrVoice
		}
		return voice, nil
	}
	options := c.voiceOptions(ctx, name, p, key)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if options.Notice != "" {
		return "", ErrCatalog
	}
	if voice == "" {
		if len(options.Voices) == 0 {
			return "", ErrEmptyCatalog
		}
		return options.Voices[0].ID, nil
	}
	if !containsVoice(options.Voices, voice) {
		return "", ErrVoice
	}
	return voice, nil
}

func isMP3(data []byte) bool {
	return len(data) >= 4 && (string(data[:3]) == "ID3" ||
		(data[0] == 0xff && data[1]&0xe0 == 0xe0))
}

func containsVoice(voices []Voice, id string) bool {
	return slices.ContainsFunc(voices, func(voice Voice) bool { return voice.ID == id })
}

func validElevenLabsDefault(voice string) bool {
	return voice == "" || elevenLabsVoiceID.MatchString(voice)
}
