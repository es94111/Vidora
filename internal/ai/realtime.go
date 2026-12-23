// Microsoft MAI Realtime API streaming transcription.
//
// MAI-Transcribe-2-Streaming has no request that answers with a transcript:
// the client opens a WebSocket to /mai/v1/realtime, streams raw PCM in small
// frames and commits the buffer at each pause; the server answers with the
// finalized deltas and one completed transcript per committed span. This file
// is that transport, and it is only reached when the configured model is an
// MAI streaming model; every other model uses the one-shot endpoints in
// transcribe.go. The API reports no timestamps, so the voiced span inside each
// committed interval gives the utterance times and the cue cutting interpolates
// within it, exactly like the Gemini Live path.
package ai

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// maiHTTPError is a handshake the provider answered with an HTTP status, which
// is worth retrying on the next candidate URL when it is a 404.
type maiHTTPError struct {
	Status int
}

func (e *maiHTTPError) Error() string { return MAIHTTPMessage(e.Status) }

// maiInterval is one committed audio span waiting for its final transcript.
// Deltas accumulate the finalized text in case no completed event follows.
type maiInterval struct {
	start  float64
	end    float64
	deltas string
}

// maiSendResult is how the sender finished: nil once the whole clip was
// streamed and committed, or the failure that stopped it.
type maiSendResult struct {
	err error
}

// maiRealtimeTranscribe streams one clip through the MAI Realtime API and
// assembles its transcript, trying each candidate URL and retrying on a 404 so
// a proxy that mounts the API under a prefix is still found.
func maiRealtimeTranscribe(ctx context.Context, provider Provider, audioPath, language string,
	observer TranscriptionResponseObserver) (map[string]any, error) {
	model := strings.TrimSpace(provider.Model)
	if model == "" {
		model = MAITranscriptionModel
	}
	code := MAILanguageCode(language)
	if strings.TrimSpace(language) != "" && code == "" {
		return nil, runtimeErrorf("MAI 轉錄模型不支援語言「%s」；請改用自動偵測，或選擇模型支援的語言。", strings.TrimSpace(language))
	}
	pcm, duration, err := livePCM(ctx, audioPath, "MAI 串流轉錄")
	if err != nil {
		return nil, err
	}
	if len(pcm) == 0 {
		return nil, runtimeErrorf("MAI 串流轉錄沒有收到可傳送的音訊。")
	}
	urls := MAIRealtimeURLs(provider.BaseURL)
	var lastErr error
	for index, url := range urls {
		reply, err := maiRealtimeSession(ctx, url, provider.APIKey, model, code, language, pcm, duration, observer, provider.Retry)
		if err == nil {
			return reply, nil
		}
		lastErr = err
		var handshake *maiHTTPError
		if errors.As(err, &handshake) && handshake.Status == http.StatusNotFound && index+1 < len(urls) {
			continue
		}
		return nil, err
	}
	if lastErr == nil {
		lastErr = runtimeErrorf("MAI 串流轉錄服務位址無法解析。")
	}
	return nil, lastErr
}

// maiRealtimeSession runs one WebSocket session: configure, the whole clip,
// then the finalized transcripts. The server has no "done" frame, so the end of
// a batch is the last commit being answered or a few quiet seconds.
func maiRealtimeSession(ctx context.Context, endpoint, apiKey, model, code, language string, pcm []byte, duration float64,
	observer TranscriptionResponseObserver, policy *RetryPolicy) (map[string]any, error) {
	conn, response, err := dialWebSocketWithRetry(ctx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"api-key": {apiKey}},
	}, time.Duration(MAISetupTimeout)*time.Second, policy)
	if err != nil {
		if response != nil && response.StatusCode != 0 {
			return nil, &maiHTTPError{Status: response.StatusCode}
		}
		return nil, runtimeErrorf("無法連線 MAI 串流轉錄服務：%s", liveDetailOrType(err, apiKey))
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
				case frames <- liveFrame{ended: true, close: runtimeErrorf("MAI 串流讀取發生未預期錯誤：%v", recovered)}:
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

	if err := maiAwaitEvent(ctx, frames, apiKey, "session.created"); err != nil {
		return nil, err
	}
	transcription := map[string]any{"model": model}
	if code != "" {
		transcription["language"] = code
	}
	setup, err := json.Marshal(map[string]any{"type": "session.update", "session": map[string]any{
		"type": "transcription",
		"audio": map[string]any{"input": map[string]any{
			"format":          map[string]any{"type": "audio/pcm", "rate": livePCMRate},
			"transcription":   transcription,
			"turn_detection":  nil,
			"noise_reduction": nil,
		}},
	}})
	if err != nil {
		return nil, runtimeErrorf("無法組裝 MAI 串流轉錄請求。")
	}
	if err := liveWrite(ctx, conn, setup, apiKey); err != nil {
		return nil, runtimeErrorf("MAI 串流轉錄工作階段建立失敗：%s", err.Error())
	}
	if err := maiAwaitEvent(ctx, frames, apiKey, "session.updated"); err != nil {
		return nil, err
	}

	sendCtx, cancelSend := context.WithCancel(ctx)
	defer cancelSend()
	committed := make(chan maiInterval, 64)
	sent := make(chan maiSendResult, 1)
	go func() {
		// A panic in the uploader must surface as a send failure, not kill the
		// process; the non-blocking send keeps this goroutine from sticking
		// once the collector is gone.
		defer func() {
			if recovered := recover(); recovered != nil {
				select {
				case sent <- maiSendResult{err: runtimeErrorf("MAI 串流上傳發生未預期錯誤：%v", recovered)}:
				default:
				}
			}
		}()
		sent <- maiSendResult{err: maiSendPCM(sendCtx, conn, committed, pcm, apiKey)}
	}()

	utterances, err := maiCollect(ctx, frames, committed, sent, apiKey)
	if err != nil {
		return nil, err
	}
	// The API reports no detected language, so a fixed choice is echoed and
	// detection stays empty instead of being invented.
	echo := LanguageFromTag(language)
	if echo != "" {
		for _, utterance := range utterances {
			utterance["language"] = echo
		}
	}
	reply := LiveTranscript(utterances, duration)
	if observer != nil {
		observer(reply)
	}
	return reply, nil
}

// maiAwaitEvent waits for one handshake event; audio must not flow before the
// session is configured.
func maiAwaitEvent(ctx context.Context, frames <-chan liveFrame, apiKey, want string) error {
	timer := time.NewTimer(time.Duration(MAISetupTimeout) * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return runtimeErrorf("MAI 串流轉錄工作階段已取消。")
		case <-timer.C:
			return runtimeErrorf("MAI 串流轉錄工作階段在 %d 秒內未就緒。", MAISetupTimeout)
		case frame, open := <-frames:
			if !open || frame.ended {
				return runtimeErrorf("MAI 串流轉錄工作階段建立失敗：%s", liveDetailOrType(frame.close, apiKey))
			}
			if providerError := LiveField(frame.message, "error"); providerError != nil {
				return runtimeErrorf("MAI 串流轉錄工作階段建立失敗：%s",
					LiveDetail(LiveErrorMessage(providerError), apiKey))
			}
			if pyTextOrEmpty(LiveField(frame.message, "type")) == want {
				return nil
			}
		}
	}
}

// maiSendPCM streams the clip in 100 ms frames and commits the buffer where a
// pause or the span bound closes an utterance. The committed spans are what the
// completed transcripts are matched against.
func maiSendPCM(ctx context.Context, conn *websocket.Conn, committed chan<- maiInterval, pcm []byte, apiKey string) error {
	voicedStart := -1.0
	voicedEnd := 0.0
	silentBytes := 0
	silenceBytes := int(MAICommitSilenceSeconds * livePCMRate * 2)
	silence := maiSilencePeak(pcm)
	for offset := 0; offset < len(pcm); offset += MAIChunkBytes {
		end := min(offset+MAIChunkBytes, len(pcm))
		chunk := pcm[offset:end]
		payload, err := json.Marshal(map[string]any{
			"type":  "input_audio_buffer.append",
			"audio": base64.StdEncoding.EncodeToString(chunk),
		})
		if err != nil {
			return runtimeErrorf("無法組裝 MAI 串流轉錄請求。")
		}
		if err := liveWrite(ctx, conn, payload, apiKey); err != nil {
			return runtimeErrorf("MAI 串流轉錄連線中斷：%s", err.Error())
		}
		start := float64(offset) / (livePCMRate * 2)
		finish := float64(end) / (livePCMRate * 2)
		if maiPeak(chunk) > silence {
			if voicedStart < 0 {
				voicedStart = start
			}
			voicedEnd = finish
			silentBytes = 0
		} else if voicedStart >= 0 {
			silentBytes += len(chunk)
		}
		if voicedStart < 0 {
			continue
		}
		paused := silentBytes >= silenceBytes
		bounded := voicedEnd-voicedStart >= MAICommitMaxSeconds
		if paused || bounded || end == len(pcm) {
			if err := maiCommit(ctx, conn, committed, maiInterval{start: voicedStart, end: voicedEnd}, apiKey); err != nil {
				return err
			}
			voicedStart = -1
			silentBytes = 0
		}
	}
	return nil
}

// maiPeak is the loudest sample of a frame.
func maiPeak(chunk []byte) int {
	peak := 0
	for index := 0; index+1 < len(chunk); index += 2 {
		sample := int(int16(binary.LittleEndian.Uint16(chunk[index : index+2])))
		peak = max(peak, sample, -sample)
	}
	return peak
}

// maiSilencePeak is the peak below which a frame of this clip is a pause: twice
// the peak of its room, so that a quiet recording has pauses and speech too.
func maiSilencePeak(pcm []byte) int {
	peaks := []int{}
	for offset := 0; offset < len(pcm); offset += MAIChunkBytes {
		peaks = append(peaks, maiPeak(pcm[offset:min(offset+MAIChunkBytes, len(pcm))]))
	}
	if len(peaks) == 0 {
		return MAISilencePeak
	}
	slices.Sort(peaks)
	return max(MAIQuietestPeak, min(MAISilencePeak, 2*peaks[len(peaks)/10]))
}

// maiCommit records the span before the commit hits the wire, so the collector
// always matches a completed transcript against its interval.
func maiCommit(ctx context.Context, conn *websocket.Conn, committed chan<- maiInterval, span maiInterval, apiKey string) error {
	select {
	case committed <- span:
	case <-ctx.Done():
		return nil
	}
	payload, err := json.Marshal(map[string]any{"type": "input_audio_buffer.commit"})
	if err != nil {
		return runtimeErrorf("無法組裝 MAI 串流轉錄請求。")
	}
	if err := liveWrite(ctx, conn, payload, apiKey); err != nil {
		return runtimeErrorf("MAI 串流轉錄連線中斷：%s", err.Error())
	}
	return nil
}

// maiCollect reads the finalized deltas and completed transcripts, matching
// each completed to the oldest committed span. It returns once the clip was
// streamed and every commit was answered, or the server goes quiet; a span that
// never completed keeps its accumulated deltas.
func maiCollect(ctx context.Context, frames <-chan liveFrame, committed <-chan maiInterval, sent <-chan maiSendResult, apiKey string) ([]map[string]any, error) {
	utterances := []map[string]any{}
	pending := []maiInterval{}
	forming := ""
	finish := func() []map[string]any {
		for _, span := range pending {
			if text := strings.TrimSpace(span.deltas); text != "" {
				utterances = append(utterances, map[string]any{"text": text, "start": span.start, "end": span.end})
			}
		}
		pending = nil
		return utterances
	}
	speak := func(span maiInterval, text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			text = strings.TrimSpace(span.deltas)
		}
		if text == "" {
			return
		}
		utterances = append(utterances, map[string]any{"text": text, "start": span.start, "end": span.end})
	}
	streamed := false
	lastEvent := time.Now()
	deadline := lastEvent.Add(time.Duration(MAICollectSeconds) * time.Second)
	for {
		// Spans enter their channel before the commit is written, so draining
		// first keeps every completed matched with the right interval. Deltas
		// that arrived while the span was still streaming ride along as its
		// fallback text.
		for draining := true; draining; {
			select {
			case span := <-committed:
				span.deltas, forming = forming, ""
				pending = append(pending, span)
			default:
				draining = false
			}
		}
		if streamed && len(pending) == 0 {
			return utterances, nil
		}
		now := time.Now()
		idleLeft := MAIIdleSeconds - now.Sub(lastEvent).Seconds()
		totalLeft := deadline.Sub(now).Seconds()
		if idleLeft <= 0 || totalLeft <= 0 {
			return finish(), nil
		}
		timer := time.NewTimer(durationSeconds(min(idleLeft, min(totalLeft, livePollSeconds))))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, runtimeErrorf("MAI 串流轉錄工作已取消。")
		case <-timer.C:
			continue
		case result := <-sent:
			timer.Stop()
			streamed = true
			if result.err != nil {
				return nil, result.err
			}
			lastEvent = time.Now()
		case frame, open := <-frames:
			timer.Stop()
			if !open || frame.ended {
				if text := finish(); len(text) > 0 || liveCloseIsClean(frame.close) {
					return text, nil
				}
				return nil, runtimeErrorf("MAI 串流轉錄連線中斷：%s", liveDetailOrType(frame.close, apiKey))
			}
			lastEvent = time.Now()
			event := pyTextOrEmpty(LiveField(frame.message, "type"))
			switch {
			case event == "error" || strings.HasSuffix(event, ".failed"):
				detail := LiveErrorMessage(LiveField(frame.message, "error"))
				return nil, runtimeErrorf("MAI 串流轉錄失敗：%s", LiveDetail(detail, apiKey))
			case strings.HasSuffix(event, ".delta"):
				// The delta is final text to append verbatim: no spaces are
				// inserted or removed between events. Before a commit it
				// belongs to the span still forming; after one it completes
				// the oldest unfinished span.
				text := pyTextOrEmpty(LiveField(frame.message, "delta"))
				if text == "" {
					continue
				}
				if len(pending) == 0 {
					forming += text
					continue
				}
				pending[0].deltas += text
			case strings.HasSuffix(event, ".completed"):
				if len(pending) == 0 {
					continue
				}
				span := pending[0]
				pending = pending[1:]
				speak(span, pyTextOrEmpty(LiveField(frame.message, "transcript")))
			}
		}
	}
}
