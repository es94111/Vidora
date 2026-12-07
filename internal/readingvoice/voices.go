package readingvoice

import "context"

type Voice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type VoiceOptions struct {
	Voices         []Voice `json:"voices"`
	Notice         string  `json:"notice,omitempty"`
	DefaultVoiceID string  `json:"default_voice_id,omitempty"`
}

var openAIVoicesLegacy = []Voice{
	{"alloy", "Alloy"}, {"ash", "Ash"}, {"coral", "Coral"}, {"echo", "Echo"},
	{"fable", "Fable"}, {"onyx", "Onyx"}, {"nova", "Nova"}, {"sage", "Sage"}, {"shimmer", "Shimmer"},
}

var openAIVoices = append(append([]Voice{}, openAIVoicesLegacy...),
	Voice{"ballad", "Ballad"}, Voice{"verse", "Verse"}, Voice{"marin", "Marin"}, Voice{"cedar", "Cedar"})

func legacyOpenAIModel(model string) bool { return model == "tts-1" || model == "tts-1-hd" }

// Voices returns built-in voices or an optional server fallback. The web
// handler adds the signed-in owner's ElevenLabs presets from Vidora's database.
func (c *Client) Voices(ctx context.Context, name string) (VoiceOptions, error) {
	if name == ElevenLabs {
		defaultID := c.providers[ElevenLabs].defaultVoice
		options := VoiceOptions{Voices: []Voice{}, DefaultVoiceID: defaultID}
		if defaultID != "" {
			options.Voices = append(options.Voices, Voice{ID: defaultID, Name: "伺服器預設音色"})
		}
		return options, nil
	}
	p, _, err := c.configuredProvider(ctx, name)
	if err != nil {
		return VoiceOptions{}, err
	}
	return VoiceOptions{Voices: builtinVoices(name, p)}, nil
}

func builtinVoices(name string, p provider) []Voice {
	if name == Gemini {
		return geminiVoices
	}
	if legacyOpenAIModel(p.model) {
		return openAIVoicesLegacy
	}
	return openAIVoices
}
