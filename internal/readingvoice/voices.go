package readingvoice

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Voice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type VoiceOptions struct {
	Voices []Voice `json:"voices"`
	Notice string  `json:"notice,omitempty"`
}

type cachedVoices struct {
	key     [sha256.Size]byte
	expires time.Time
	options VoiceOptions
}

var openAIVoicesLegacy = []Voice{
	{"alloy", "Alloy"}, {"ash", "Ash"}, {"coral", "Coral"}, {"echo", "Echo"},
	{"fable", "Fable"}, {"onyx", "Onyx"}, {"nova", "Nova"}, {"sage", "Sage"}, {"shimmer", "Shimmer"},
}

var openAIVoices = append(append([]Voice{}, openAIVoicesLegacy...),
	Voice{"ballad", "Ballad"}, Voice{"verse", "Verse"}, Voice{"marin", "Marin"}, Voice{"cedar", "Cedar"})

func legacyOpenAIModel(model string) bool { return model == "tts-1" || model == "tts-1-hd" }

func (c *Client) Voices(ctx context.Context, name string) (VoiceOptions, error) {
	p, key, err := c.configuredProvider(ctx, name)
	if err != nil {
		return VoiceOptions{}, err
	}
	options := c.voiceOptions(ctx, name, p, key)
	if name == ElevenLabs && len(options.Voices) == 0 {
		switch {
		case options.Notice == "" && p.defaultVoice == "":
			options.Notice = "ElevenLabs 帳號目前沒有可用音色，請管理員先在 ElevenLabs 加入或建立音色。"
		case options.Notice != "" && p.defaultVoice != "":
			options.Notice = "暫時無法取得 ElevenLabs 音色清單，可先使用管理員指定的預設音色。"
		}
	}
	return options, nil
}

func (c *Client) voiceOptions(ctx context.Context, name string, p provider, key string) VoiceOptions {
	if name == Gemini {
		return VoiceOptions{Voices: geminiVoices}
	}
	if name == OpenAI {
		if legacyOpenAIModel(p.model) {
			return VoiceOptions{Voices: openAIVoicesLegacy}
		}
		return VoiceOptions{Voices: openAIVoices}
	}
	return c.elevenLabsVoices(ctx, key)
}

func (c *Client) elevenLabsVoices(ctx context.Context, key string) VoiceOptions {
	lookupCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	unavailable := VoiceOptions{Voices: []Voice{}, Notice: "無法取得 ElevenLabs 音色清單，請管理員確認金鑰有讀取音色的權限。"}
	// Allow one refresh at a time. Callers that stop waiting leave the queue
	// immediately, including while another client's refresh is in progress.
	select {
	case c.catalogSlot <- struct{}{}:
		defer func() { <-c.catalogSlot }()
	case <-lookupCtx.Done():
		return unavailable
	}
	if lookupCtx.Err() != nil {
		return unavailable
	}
	keyHash := sha256.Sum256([]byte(key))
	if c.eleven.key == keyHash && c.eleven.expires.After(time.Now()) {
		return c.eleven.options
	}
	opts, ttl := unavailable, 20*time.Second
	if voices, ok := c.fetchElevenLabsVoices(lookupCtx, key); ok {
		opts, ttl = VoiceOptions{Voices: voices}, 5*time.Minute
	}
	if ctx.Err() == nil {
		c.eleven = cachedVoices{key: keyHash, expires: time.Now().Add(ttl), options: opts}
	}
	return opts
}

type elevenVoicePage struct {
	Voices []struct {
		ID   string `json:"voice_id"`
		Name string `json:"name"`
	} `json:"voices"`
	HasMore   bool   `json:"has_more"`
	NextToken string `json:"next_page_token"`
}

func (c *Client) fetchElevenLabsVoices(ctx context.Context, key string) ([]Voice, bool) {
	voices := []Voice{}
	seenVoices, tokens := map[string]bool{}, map[string]bool{}
	token := ""
	for range 50 {
		page, ok := c.fetchElevenLabsVoicePage(ctx, key, token)
		if !ok {
			return nil, false
		}
		for _, raw := range page.Voices {
			label := strings.TrimSpace(raw.Name)
			if label != "" && elevenLabsVoiceID.MatchString(raw.ID) && !seenVoices[raw.ID] {
				voices = append(voices, Voice{ID: raw.ID, Name: label})
				seenVoices[raw.ID] = true
			}
		}
		if !page.HasMore {
			return voices, true
		}
		token = page.NextToken
		if token == "" || tokens[token] {
			break
		}
		tokens[token] = true
	}
	return nil, false
}

func (c *Client) fetchElevenLabsVoicePage(ctx context.Context, key, token string) (elevenVoicePage, bool) {
	query := url.Values{"page_size": {"100"}, "include_total_count": {"false"}}
	if token != "" {
		query.Set("next_page_token", token)
	}
	var page elevenVoicePage
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.elevenlabs.io/v2/voices?"+query.Encode(), nil)
	if err != nil {
		return page, false
	}
	request.Header.Set("xi-api-key", key)
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return page, false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return page, false
	}
	const maxVoicePageBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maxVoicePageBytes+1))
	if err != nil || len(data) > maxVoicePageBytes {
		return page, false
	}
	if err := json.Unmarshal(data, &page); err != nil || page.Voices == nil {
		return page, false
	}
	return page, true
}
