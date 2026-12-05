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
	"strings"
	"time"
)

const (
	OpenAI     = "openai"
	ElevenLabs = "elevenlabs"

	maxAudioBytes = 8 << 20
)

var (
	ErrUnavailable = errors.New("speech provider unavailable")
	ErrBusy        = errors.New("speech provider busy")
	ErrGeneration  = errors.New("speech generation failed")
)

var elevenLabsVoiceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

type provider struct {
	url       string
	keyHeader string
	key       string
	payload   func(string) map[string]string
}

type Client struct {
	providers map[string]provider
	http      *http.Client
	slots     chan struct{}
}

func New(getenv func(string) string) *Client {
	option := func(name, fallback string) string {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			return value
		}
		return fallback
	}
	c := &Client{
		providers: make(map[string]provider),
		slots:     make(chan struct{}, 4),
		http: &http.Client{
			Timeout: 65 * time.Second,
			// Refuse redirects so a provider credential stays on its own host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if key := option("VIDORA_OPENAI_TTS_API_KEY", ""); key != "" {
		model := option("VIDORA_OPENAI_TTS_MODEL", "gpt-4o-mini-tts")
		voice := option("VIDORA_OPENAI_TTS_VOICE", "marin")
		c.providers[OpenAI] = provider{
			url:       "https://api.openai.com/v1/audio/speech",
			keyHeader: "Authorization", key: "Bearer " + key,
			payload: func(text string) map[string]string {
				return map[string]string{"input": text, "model": model, "voice": voice, "response_format": "mp3"}
			},
		}
	}
	voiceID := option("VIDORA_ELEVENLABS_TTS_VOICE_ID", "JBFqnCBsd6RMkjVDRZzb")
	if key := option("VIDORA_ELEVENLABS_TTS_API_KEY", ""); key != "" && elevenLabsVoiceID.MatchString(voiceID) {
		model := option("VIDORA_ELEVENLABS_TTS_MODEL", "eleven_multilingual_v2")
		c.providers[ElevenLabs] = provider{
			url:       "https://api.elevenlabs.io/v1/text-to-speech/" + voiceID + "?output_format=mp3_44100_128",
			keyHeader: "xi-api-key", key: key,
			payload: func(text string) map[string]string {
				return map[string]string{"text": text, "model_id": model}
			},
		}
	}
	return c
}

func (c *Client) Providers() []string {
	available := make([]string, 0, len(c.providers))
	for _, name := range []string{OpenAI, ElevenLabs} {
		if _, ok := c.providers[name]; ok {
			available = append(available, name)
		}
	}
	return available
}

func (c *Client) Synthesize(ctx context.Context, name, text string) ([]byte, error) {
	p, ok := c.providers[name]
	if !ok {
		return nil, ErrUnavailable
	}
	if strings.TrimSpace(text) == "" || len(text) > maxPartBytes {
		return nil, ErrGeneration
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		return nil, ErrBusy
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, err := json.Marshal(p.payload(text))
	if err != nil {
		return nil, ErrGeneration
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(body))
	if err != nil {
		return nil, ErrGeneration
	}
	request.Header.Set("Accept", "audio/mpeg")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(p.keyHeader, p.key)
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

func isMP3(data []byte) bool {
	return len(data) >= 4 && (string(data[:3]) == "ID3" ||
		(data[0] == 0xff && data[1]&0xe0 == 0xe0))
}
