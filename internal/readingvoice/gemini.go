package readingvoice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// geminiVoices is Google's prebuilt voice catalog for the Gemini TTS models.
// The API accepts exactly these names, so the catalog is static and never
// needs a network lookup, mirroring the OpenAI catalog.
var geminiVoices = []Voice{
	{"Zephyr", "Zephyr"}, {"Puck", "Puck"}, {"Charon", "Charon"}, {"Kore", "Kore"},
	{"Fenrir", "Fenrir"}, {"Leda", "Leda"}, {"Orus", "Orus"}, {"Aoede", "Aoede"},
	{"Callirrhoe", "Callirrhoe"}, {"Autonoe", "Autonoe"}, {"Enceladus", "Enceladus"},
	{"Iapetus", "Iapetus"}, {"Umbriel", "Umbriel"}, {"Algieba", "Algieba"},
	{"Despina", "Despina"}, {"Erinome", "Erinome"}, {"Algenib", "Algenib"},
	{"Rasalgethi", "Rasalgethi"}, {"Laomedeia", "Laomedeia"}, {"Alnilam", "Alnilam"},
	{"Schedar", "Schedar"}, {"Gacrux", "Gacrux"}, {"Pulcherrima", "Pulcherrima"},
	{"Achird", "Achird"}, {"Zubenelgenubi", "Zubenelgenubi"},
	{"Vindemiatrix", "Vindemiatrix"}, {"Sadachbia", "Sadachbia"},
	{"Sadaltager", "Sadaltager"}, {"Sulafat", "Sulafat"},
}

type geminiContentPart struct {
	Text string `json:"text"`
}

type geminiContent struct {
	Parts []geminiContentPart `json:"parts"`
}

type geminiSpeechRequest struct {
	Contents         []geminiContent `json:"contents"`
	GenerationConfig struct {
		ResponseModalities []string `json:"responseModalities"`
		SpeechConfig       struct {
			VoiceConfig struct {
				PrebuiltVoiceConfig struct {
					VoiceName string `json:"voiceName"`
				} `json:"prebuiltVoiceConfig"`
			} `json:"voiceConfig"`
		} `json:"speechConfig"`
	} `json:"generationConfig"`
}

type geminiSpeechResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				InlineData *struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

// Gemini answers with base64 PCM (audio/L16, 24 kHz, mono, 16-bit) inside a
// JSON envelope, so the response can be much larger than the MP3 the reading
// pipeline finally serves.
const maxGeminiResponseBytes = 32 << 20

func (c *Client) synthesizeGemini(ctx, parent context.Context, p provider, key, voice, text string) (*Result, error) {
	var payload geminiSpeechRequest
	payload.Contents = []geminiContent{{Parts: []geminiContentPart{{Text: text}}}}
	payload.GenerationConfig.ResponseModalities = []string{"AUDIO"}
	payload.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName = voice
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, newFailure(CodeUnknown, ErrGeneration)
	}
	endpoint := "https://generativelanguage.googleapis.com/v1beta/models/" + p.model + ":generateContent"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, newFailure(CodeUnknown, ErrGeneration)
	}
	request.Header.Set("x-goog-api-key", key)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return nil, transportFailure(parent, ctx)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// Read only to classify (Gemini's documented error status strings);
		// the body itself is never stored or returned.
		errorBody, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
		return nil, failureForStatus(Gemini, response.StatusCode, errorBody, response.Header)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxGeminiResponseBytes+1))
	if err != nil {
		// Same rule as the MP3 path: a caller cancellation or the synthesis
		// deadline mid-body is not malformed audio.
		failure := transportFailure(parent, ctx)
		if classified, ok := failure.(*Failure); ok {
			classified.HTTPStatus = response.StatusCode
		}
		return nil, failure
	}
	if len(data) > maxGeminiResponseBytes {
		return nil, invalidAudioFailure(response.StatusCode)
	}
	var answer geminiSpeechResponse
	if err := json.Unmarshal(data, &answer); err != nil || len(answer.Candidates) == 0 {
		return nil, invalidAudioFailure(response.StatusCode)
	}
	var encoded string
	for _, part := range answer.Candidates[0].Content.Parts {
		if part.InlineData != nil && part.InlineData.Data != "" {
			encoded = part.InlineData.Data
			break
		}
	}
	if encoded == "" {
		return nil, invalidAudioFailure(response.StatusCode)
	}
	pcm, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
	if err != nil || len(pcm) == 0 {
		return nil, invalidAudioFailure(response.StatusCode)
	}
	audio, err := c.pcmToMP3(ctx, pcm)
	if err != nil {
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		if ctx.Err() != nil {
			return nil, newFailure(CodeTimeout, ErrGeneration)
		}
		// The provider answered with audio we could not convert: a local
		// processing (storage-side) failure, not a provider failure.
		failure := newFailure(CodeStorageFailed, ErrGeneration)
		failure.HTTPStatus = response.StatusCode
		return nil, failure
	}
	if len(audio) > maxAudioBytes || !isMP3(audio) {
		return nil, invalidAudioFailure(response.StatusCode)
	}
	return &Result{
		Audio:             audio,
		Voice:             voice,
		Model:             p.model,
		ProviderRequestID: headerRequestID(response.Header, requestIDHeader(Gemini)),
		UpstreamStatus:    response.StatusCode,
	}, nil
}

// invalidAudioFailure is a 200 response whose payload is not usable audio.
func invalidAudioFailure(status int) *Failure {
	failure := newFailure(CodeInvalidAudio, ErrGeneration)
	failure.HTTPStatus = status
	return failure
}

// ffmpegPCMToMP3 converts Gemini's raw PCM answer (s16le, 24 kHz, mono) to
// MP3 with the system ffmpeg, following the invocation pattern of
// internal/speech: LookPath first, a bounded context, and no shell.
func ffmpegPCMToMP3(ctx context.Context, pcm []byte) ([]byte, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "vidora-gemini-tts-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "input.pcm")
	output := filepath.Join(dir, "output.mp3")
	if err := os.WriteFile(input, pcm, 0o600); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "s16le", "-ar", "24000", "-ac", "1", "-i", input,
		"-codec:a", "libmp3lame", "-b:a", "128k", output)
	if combined, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg PCM 轉 MP3 失敗：%s", tailText(string(combined), 300))
	}
	return os.ReadFile(output)
}

func tailText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}
