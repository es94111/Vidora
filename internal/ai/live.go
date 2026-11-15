// Gemini Live API streaming transcription.
//
// The Live API has no single request that answers with a transcript: the client
// opens a WebSocket, sends raw PCM in 100 ms frames and collects the finalized
// utterances the server emits as each spoken turn ends. This file is that
// transport, and it is only reached when the configured model is a Live model;
// every other model uses the one-shot interactions endpoint in transcribe.go.
package ai

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	livePCMRate       = 16000
	liveCloseTimeout  = 5 * time.Second
	liveFFmpegTimeout = 120 * time.Second
	livePollSeconds   = 0.5
)

// liveHTTPError is a Live API handshake the provider answered with an HTTP
// status, which is worth retrying on the next candidate URL when it is a 404.
type liveHTTPError struct {
	Status int
}

func (e *liveHTTPError) Error() string { return LiveHTTPMessage(e.Status) }

// geminiLiveTranscribe streams one clip through the Live API and assembles its
// transcript, trying each candidate URL and retrying on a 404 so a proxy that
// mounts the native API under a prefix is still found.
func geminiLiveTranscribe(ctx context.Context, provider Provider, audioPath, language string, roots []string) (map[string]any, error) {
	model := strings.TrimSpace(provider.Model)
	if model == "" {
		model = GeminiTranscriptionModel
	}
	wireModel := model
	if !strings.HasPrefix(wireModel, "models/") {
		wireModel = "models/" + wireModel
	}
	pcm, duration, err := livePCM(ctx, audioPath, "Gemini Live 轉錄")
	if err != nil {
		return nil, err
	}
	if len(pcm) == 0 {
		return nil, runtimeErrorf("Gemini Live 轉錄沒有收到可傳送的音訊。")
	}
	transcription := map[string]any{}
	if code := GeminiLanguageCode(language); code != "" {
		transcription["languageCodes"] = []any{code}
	}
	setup := map[string]any{"setup": map[string]any{
		"model":                   wireModel,
		"generationConfig":        map[string]any{"responseModalities": []any{"TEXT"}},
		"inputAudioTranscription": transcription,
	}}

	candidates := roots
	if len(candidates) == 0 {
		candidates = GeminiAPIRoots(provider.BaseURL)
	}
	urls := GeminiLiveURLs(candidates, provider.APIKey)
	var lastErr error
	for index, url := range urls {
		reply, err := geminiLiveSession(ctx, url, provider.APIKey, setup, pcm, duration, provider.Retry)
		if err == nil {
			return reply, nil
		}
		lastErr = err
		var handshake *liveHTTPError
		if errors.As(err, &handshake) && handshake.Status == http.StatusNotFound && index+1 < len(urls) {
			continue
		}
		return nil, err
	}
	if lastErr == nil {
		lastErr = runtimeErrorf("Gemini Live 轉錄連線失敗。")
	}
	return nil, lastErr
}

// liveFrame is one frame from the reader, or the reason the connection ended.
type liveFrame struct {
	message map[string]any
	close   error
	ended   bool
}

// trySendLiveFrame forwards one reader frame without ever blocking forever:
// when the consumer returns early (setup timeout, upload failure, cancel) a
// blocking send on a full buffer would leak this goroutine. It reports false
// when the reader context ended before delivery.
func trySendLiveFrame(readCtx context.Context, frames chan<- liveFrame, frame liveFrame) bool {
	select {
	case frames <- frame:
		return true
	case <-readCtx.Done():
		return false
	}
}

// geminiLiveSession runs one WebSocket session: setup, the whole clip, then the
// finalized turns. The server has no "done" frame, so the end of a batch is the
// connection closing or a few quiet seconds after audioStreamEnd.
func geminiLiveSession(ctx context.Context, url, apiKey string, setup map[string]any, pcm []byte, duration float64,
	policy *RetryPolicy) (map[string]any, error) {
	conn, response, err := dialWebSocketWithRetry(ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"X-Goog-Api-Key": {apiKey}},
	}, time.Duration(GeminiLiveSetupTimeout)*time.Second, policy)
	if err != nil {
		if response != nil && response.StatusCode != 0 {
			return nil, &liveHTTPError{Status: response.StatusCode}
		}
		return nil, runtimeErrorf("無法連線 Gemini Live 轉錄服務：%s", liveDetailOrType(err, apiKey))
	}
	defer func() {
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()

	readCtx, stopReading := context.WithCancel(ctx)
	defer stopReading()
	frames := make(chan liveFrame, 64)
	go func() {
		defer close(frames)
		// Registered after close(frames): runs first, so a panic still ends in
		// a closed channel instead of killing the process (review 高風險 #2).
		defer func() {
			if recovered := recover(); recovered != nil {
				select {
				case frames <- liveFrame{ended: true, close: fmt.Errorf("MAI 串流讀取發生未預期錯誤：%v", recovered)}:
				default:
				}
			}
		}()
		for {
			_, data, readErr := conn.Read(readCtx)
			if readErr != nil {
				// 非阻塞送出（trySendLiveFrame）：consumer 提早返回時
				// 阻塞 send 會讓此 goroutine 永久洩漏。
				trySendLiveFrame(readCtx, frames, liveFrame{ended: true, close: readErr})
				return
			}
			if !trySendLiveFrame(readCtx, frames, liveFrame{message: LiveMessage(data)}) {
				return
			}
		}
	}()

	encoded, err := json.Marshal(setup)
	if err != nil {
		return nil, runtimeErrorf("無法組裝 Gemini Live 轉錄請求。")
	}
	if err := liveWrite(ctx, conn, encoded, apiKey); err != nil {
		return nil, runtimeErrorf("Gemini Live 轉錄工作階段建立失敗：%s", err.Error())
	}
	if err := liveAwaitSetup(ctx, frames, apiKey); err != nil {
		return nil, err
	}
	if err := liveSendPCM(ctx, conn, frames, pcm, apiKey); err != nil {
		return nil, err
	}
	end, err := json.Marshal(map[string]any{"realtimeInput": map[string]any{"audioStreamEnd": true}})
	if err != nil {
		return nil, runtimeErrorf("無法組裝 Gemini Live 轉錄請求。")
	}
	if err := liveWrite(ctx, conn, end, apiKey); err != nil {
		return nil, runtimeErrorf("%s", liveCloseFailure(frames, err.Error(), apiKey))
	}
	utterances, err := liveCollect(ctx, frames, apiKey)
	if err != nil {
		return nil, err
	}
	if len(utterances) == 0 {
		return nil, runtimeErrorf("Gemini Live 轉錄服務沒有回傳文字，請稍後重試。")
	}
	return LiveTranscript(utterances, duration), nil
}

// liveWrite sends one text frame within the setup timeout.
func liveWrite(ctx context.Context, conn *websocket.Conn, payload []byte, apiKey string) error {
	writeCtx, cancel := context.WithTimeout(ctx, time.Duration(GeminiLiveSetupTimeout)*time.Second)
	defer cancel()
	if err := conn.Write(writeCtx, websocket.MessageText, payload); err != nil {
		return errors.New(liveDetailOrType(err, apiKey))
	}
	return nil
}

// liveAwaitSetup waits for setupComplete; audio must not be sent before it.
func liveAwaitSetup(ctx context.Context, frames <-chan liveFrame, apiKey string) error {
	timer := time.NewTimer(time.Duration(GeminiLiveSetupTimeout) * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return runtimeErrorf("Gemini Live 轉錄工作階段已取消。")
		case <-timer.C:
			return runtimeErrorf("Gemini Live 轉錄工作階段在 %d 秒內未就緒。", GeminiLiveSetupTimeout)
		case frame, open := <-frames:
			if !open || frame.ended {
				return runtimeErrorf("Gemini Live 轉錄工作階段建立失敗：%s", liveDetailOrType(frame.close, apiKey))
			}
			if providerError := LiveField(frame.message, "error"); providerError != nil {
				return runtimeErrorf("Gemini Live 轉錄工作階段建立失敗：%s",
					LiveDetail(LiveErrorMessage(providerError), apiKey))
			}
			if LiveField(frame.message, "setupComplete") != nil {
				return nil
			}
		}
	}
}

// liveSendPCM streams the clip in 100 ms chunks, stopping as soon as the socket
// fails.
func liveSendPCM(ctx context.Context, conn *websocket.Conn, frames <-chan liveFrame, pcm []byte, apiKey string) error {
	for offset := 0; offset < len(pcm); offset += GeminiLiveChunkBytes {
		end := min(offset+GeminiLiveChunkBytes, len(pcm))
		select {
		case frame, open := <-frames:
			if !open || frame.ended {
				return runtimeErrorf("%s", liveCloseFailure(frames, liveDetailOrType(frame.close, apiKey), apiKey))
			}
			if providerError := LiveField(frame.message, "error"); providerError != nil {
				return runtimeErrorf("Gemini Live 轉錄失敗：%s", LiveDetail(LiveErrorMessage(providerError), apiKey))
			}
		default:
		}
		payload := map[string]any{"realtimeInput": map[string]any{"audio": map[string]any{
			"data":     base64.StdEncoding.EncodeToString(pcm[offset:end]),
			"mimeType": fmt.Sprintf("audio/pcm;rate=%d", livePCMRate),
		}}}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return runtimeErrorf("無法組裝 Gemini Live 轉錄請求。")
		}
		if err := liveWrite(ctx, conn, encoded, apiKey); err != nil {
			return runtimeErrorf("%s", liveCloseFailure(frames, err.Error(), apiKey))
		}
	}
	return nil
}

// liveCollect reads finalized utterances until the server goes quiet.
func liveCollect(ctx context.Context, frames <-chan liveFrame, apiKey string) ([]map[string]any, error) {
	utterances := make([]map[string]any, 0, 8)
	lastEvent := time.Now()
	deadline := lastEvent.Add(time.Duration(GeminiLiveCollectSeconds) * time.Second)
	for {
		now := time.Now()
		idleLeft := GeminiLiveIdleSeconds - now.Sub(lastEvent).Seconds()
		totalLeft := deadline.Sub(now).Seconds()
		if idleLeft <= 0 || totalLeft <= 0 {
			return utterances, nil
		}
		timer := time.NewTimer(durationSeconds(min(idleLeft, min(totalLeft, livePollSeconds))))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, runtimeErrorf("Gemini Live 轉錄工作已取消。")
		case <-timer.C:
			continue
		case frame, open := <-frames:
			timer.Stop()
			if !open || frame.ended {
				if len(utterances) > 0 || liveCloseIsClean(frame.close) {
					return utterances, nil
				}
				return nil, runtimeErrorf("%s", liveCloseFailure(frames, liveDetailOrType(frame.close, apiKey), apiKey))
			}
			lastEvent = time.Now()
			if providerError := LiveField(frame.message, "error"); providerError != nil {
				return nil, runtimeErrorf("Gemini Live 轉錄失敗：%s", LiveDetail(LiveErrorMessage(providerError), apiKey))
			}
			content, ok := LiveField(frame.message, "serverContent").(map[string]any)
			if !ok {
				continue
			}
			final, ok := LiveField(content, "inputTranscription").(map[string]any)
			if !ok {
				continue
			}
			text := strings.TrimSpace(pyTextOrEmpty(final["text"]))
			if text == "" {
				continue
			}
			utterance := map[string]any{
				"text":     text,
				"language": strings.TrimSpace(pyTextOrEmpty(LiveField(final, "languageCode"))),
			}
			if start := DurationSeconds(LiveField(final, "startOffset")); start != nil {
				utterance["start"] = *start
			}
			if finish := DurationSeconds(LiveField(final, "endOffset")); finish != nil {
				utterance["end"] = *finish
			}
			utterances = append(utterances, utterance)
		}
	}
}

func durationSeconds(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

// liveCloseFailure is the most useful message for a connection that ended
// mid-session: a provider error frame if there was one, otherwise the reason.
func liveCloseFailure(frames <-chan liveFrame, detail, apiKey string) string {
	for {
		select {
		case frame, open := <-frames:
			if !open || frame.ended {
				return liveCloseFailureText(detail)
			}
			if providerError := LiveField(frame.message, "error"); providerError != nil {
				return "Gemini Live 轉錄失敗：" + LiveDetail(LiveErrorMessage(providerError), apiKey)
			}
		default:
			return liveCloseFailureText(detail)
		}
	}
}

func liveCloseFailureText(detail string) string {
	if detail == "" {
		return "Gemini Live 轉錄連線中斷"
	}
	return "Gemini Live 轉錄連線中斷：" + detail
}

// liveDetailOrType is a provider message safe to show, or the Go type name when
// the error carries no text, so a bare failure still says what happened.
func liveDetailOrType(err error, apiKey string) string {
	if err == nil {
		return ""
	}
	if detail := LiveDetail(err, apiKey); detail != "" {
		return detail
	}
	return fmt.Sprintf("%T", err)
}

// liveCloseIsClean reports whether the connection ended with the normal 1000
// completion the Live API sends once a batch is done.
func liveCloseIsClean(err error) bool {
	return websocket.CloseStatus(err) == websocket.StatusNormalClosure
}

// livePCM is raw 16 kHz mono 16-bit PCM for a streaming session, converted with
// FFmpeg unless the clip already is that format. The service label names the
// streaming path in the operator-facing failure.
func livePCM(ctx context.Context, audioPath, service string) ([]byte, float64, error) {
	if pcm, ok := readLiveWAV(audioPath); ok {
		return pcm, float64(len(pcm)) / (livePCMRate * 2), nil
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, 0, runtimeErrorf("%s需要 16 kHz 單聲道 WAV；找不到 FFmpeg 可轉換其他音訊。", service)
	}
	convertCtx, cancel := context.WithTimeout(ctx, liveFFmpegTimeout)
	defer cancel()
	command := exec.CommandContext(convertCtx, ffmpeg, "-hide_banner", "-loglevel", "error",
		"-i", audioPath, "-vn", "-ac", "1", "-ar", fmt.Sprint(livePCMRate),
		"-f", "s16le", "-acodec", "pcm_s16le", "pipe:1")
	var stderr strings.Builder
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, 0, runtimeErrorf("FFmpeg 音訊轉換失敗：%s", tailText(stderr.String(), 500))
	}
	return output, float64(len(output)) / (livePCMRate * 2), nil
}

// readLiveWAV returns the samples of a WAV that already is 16 kHz mono 16-bit,
// and reports whether it was one.
func readLiveWAV(audioPath string) ([]byte, bool) {
	data, err := os.ReadFile(audioPath)
	if err != nil || len(data) < 44 {
		return nil, false
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, false
	}
	channels, rate, bits := 0, 0, 0
	for offset := 12; offset+8 <= len(data); {
		identifier := string(data[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		body := offset + 8
		switch identifier {
		case "fmt ":
			if body+16 > len(data) {
				return nil, false
			}
			if binary.LittleEndian.Uint16(data[body:body+2]) != 1 {
				return nil, false
			}
			channels = int(binary.LittleEndian.Uint16(data[body+2 : body+4]))
			rate = int(binary.LittleEndian.Uint32(data[body+4 : body+8]))
			bits = int(binary.LittleEndian.Uint16(data[body+14 : body+16]))
		case "data":
			end := min(body+size, len(data))
			if channels != 1 || rate != livePCMRate || bits != 16 {
				return nil, false
			}
			return data[body:end], true
		}
		offset = body + size
		if size%2 == 1 {
			offset++
		}
	}
	return nil, false
}
