package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
)

// uploadExtensions is UPLOAD_EXTENSIONS: the container formats the replace
// routes accept.
var uploadExtensions = map[string]bool{
	".mp4": true, ".m4v": true, ".mov": true, ".webm": true,
	".mkv": true, ".avi": true, ".mpg": true, ".mpeg": true,
}

// uploadDrainBytes is UPLOAD_DRAIN_BYTES: how much of a rejected chunk body is
// read back so the client reliably receives the error response.
const uploadDrainBytes = 8 * 1024 * 1024

// uploadRejected carries the status and message of a refused upload.
type uploadRejected struct {
	Status  int
	Message string
}

func (e *uploadRejected) Error() string { return e.Message }

func rejectUpload(status int, message string) *uploadRejected {
	return &uploadRejected{Status: status, Message: message}
}

// validateUpload mirrors _validate_upload and returns the media type to store.
func validateUpload(filename, contentType string, size int64) (string, error) {
	limit, err := maxUploadBytes()
	if err != nil {
		return "", rejectUpload(http.StatusInternalServerError, MessageInternal)
	}
	if size <= 0 {
		return "", rejectUpload(http.StatusBadRequest, "影片檔案是空的。")
	}
	if size > limit {
		message := "檔案超過上傳上限（" + strconv.FormatInt(limit/(1024*1024*1024), 10) + " GB）。"
		return "", rejectUpload(http.StatusRequestEntityTooLarge, message)
	}
	extension := strings.ToLower(filepath.Ext(filename))
	if audioType := media.AudioContentType(filename); audioType != "" {
		if contentType != "" && !strings.HasPrefix(contentType, "audio/") &&
			!strings.HasPrefix(contentType, "application/octet-stream") &&
			!(extension == ".m4a" && strings.HasPrefix(contentType, "video/mp4")) {
			return "", rejectUpload(http.StatusUnsupportedMediaType, "請上傳 MP3、M4A 或 WAV 音檔。")
		}
		return audioType, nil
	}
	if !uploadExtensions[extension] {
		return "", rejectUpload(http.StatusUnsupportedMediaType, "支援 MP4、MOV、WebM、MKV、AVI、MPG 格式。")
	}
	if !strings.HasPrefix(contentType, "video/") && !strings.HasPrefix(contentType, "application/octet-stream") {
		return "", rejectUpload(http.StatusUnsupportedMediaType, "請上傳影片檔案。")
	}
	return contentTypeForName(filename), nil
}

// requireUploadVideo is _require_upload_video: the target must exist and must
// not be mid-job, because replacing media under a running job confuses it.
func (s *Server) requireUploadVideo(w http.ResponseWriter, r *http.Request, videoID string) (string, bool) {
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return "", false
	}
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return "", false
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return "", false
	}
	active, err := s.activeVideoJob(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return "", false
	}
	if active {
		s.writeError(w, http.StatusConflict, "這部影片正在背景處理，請等待完成後再替換檔案。")
		return "", false
	}
	return owner, true
}

type processingOptions struct {
	query            url.Values
	selection        map[string]any
	reviewRounds     int
	correctionPasses *int // nil follows the deployment default
}

// Validate before accepting an upload or generating reading assets. URL.Query
// silently drops malformed pairs, which could hide duplicate paid options.
func (s *Server) readProcessingOptions(w http.ResponseWriter, r *http.Request) (processingOptions, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	options := processingOptions{query: query, reviewRounds: store.DefaultReviewRounds}
	for _, option := range []struct {
		name    string
		most    int
		refusal error
		use     func(int)
	}{
		{"review_rounds", ai.MaxReviewRounds, errReviewRounds, func(n int) { options.reviewRounds = n }},
		{"correction_passes", ai.MaxCorrectionPasses, errCorrectionPasses, func(n int) { options.correctionPasses = &n }},
	} {
		values, present := query[option.name]
		// Keep the legacy tolerance for unrelated malformed fields. Check
		// whether ParseQuery dropped any occurrence of the paid option.
		ok := err == nil || countQueryKey(r.URL.RawQuery, option.name) == len(values)
		if ok && present {
			var chosen int
			if chosen, ok = parseDigit(values[0], option.most); ok {
				option.use(chosen)
			}
			ok = ok && len(values) == 1
		}
		if !ok {
			s.writeError(w, http.StatusBadRequest, option.refusal.Error())
			return processingOptions{}, false
		}
	}
	return options, true
}

// Validate language before reading a body or consuming a resumable session.
func (s *Server) readUploadOptions(w http.ResponseWriter, r *http.Request) (processingOptions, bool) {
	options, ok := s.readProcessingOptions(w, r)
	if !ok {
		return options, false
	}
	if auto := options.query.Get("auto_process"); auto != "1" && auto != "true" {
		return options, true
	}
	for _, key := range []string{"language", "language_selection"} {
		if n := countQueryKey(r.URL.RawQuery, key); n > 1 || n != len(options.query[key]) {
			s.writeError(w, http.StatusBadRequest, messageSelectionShape)
			return options, false
		}
	}
	if raw := strings.TrimSpace(options.query.Get("language_selection")); raw != "" {
		var selection map[string]any
		if json.Unmarshal([]byte(raw), &selection) != nil || selection == nil {
			s.writeError(w, http.StatusBadRequest, messageSelectionShape)
			return options, false
		}
	}
	selection, err := selectionPayload(nil, options.query)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return options, false
	}
	options.selection = selection
	return options, true
}

// countQueryKey counts a key in a raw query, malformed pairs included.
func countQueryKey(raw, name string) int {
	seen := 0
	for pair := range strings.SplitSeq(raw, "&") {
		key, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err == nil && decoded == name {
			seen++
		}
	}
	return seen
}

// apiUploadMedia is PUT /api/videos/{id}/media: one-shot replacement of the
// source file, optionally starting the pipeline afterwards.
func (s *Server) apiUploadMedia(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.requireUploadVideo(w, r, videoID)
	if !ok {
		return
	}
	decision, allowed := s.admitRequest(w, r, "upload", owner)
	if !allowed {
		return
	}
	defer decision.Release()
	length, lengthErr := strconv.ParseInt(strings.TrimSpace(r.Header.Get("Content-Length")), 10, 64)
	if lengthErr != nil {
		length = 0
	}
	options, ok := s.readUploadOptions(w, r)
	if !ok {
		return
	}
	filename := safeBasename(options.query.Get("filename"), "video.mp4")
	mediaType, err := validateUpload(filename, r.Header.Get("Content-Type"), length)
	if err != nil {
		s.writeUploadRejection(w, err)
		return
	}
	directory := s.uploadDirectory()
	if directory == "" {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if mkErr := os.MkdirAll(directory, 0o755); mkErr != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !media.HasUploadSpace(directory, length) {
		s.writeError(w, http.StatusInsufficientStorage, "伺服器暫存空間不足，請稍後再試。")
		return
	}
	target, createErr := os.CreateTemp(directory, "vidora-upload-")
	if createErr != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	temporary := target.Name()
	written, copyErr := copyExactly(target, r.Body, length)
	closeErr := target.Close()
	if copyErr != nil || closeErr != nil || written != length {
		_ = os.Remove(temporary)
		s.writeError(w, http.StatusBadRequest, "上傳中斷。")
		return
	}
	updated, job, finalErr := s.finalizeUpload(r, videoID, owner, temporary, filename, mediaType, options)
	if finalErr != nil {
		_ = os.Remove(temporary)
		s.writeUploadRejection(w, finalErr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"video": updated, "job": job})
}

// apiCreateUpload is POST /api/videos/{id}/uploads: open a resumable session.
func (s *Server) apiCreateUpload(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.requireUploadVideo(w, r, videoID)
	if !ok {
		return
	}
	if s.uploads == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	decision, allowed := s.admitRequest(w, r, "upload", owner)
	if !allowed {
		return
	}
	defer decision.Release()
	body, ok := readJSONBody(w, r, 64*1024)
	if !ok {
		return
	}
	filename := safeBasename(textValue(body["filename"]), "video.mp4")
	size, sizeErr := strconv.ParseInt(strings.TrimSpace(textValue(body["size"])), 10, 64)
	if sizeErr != nil {
		size = -1
		if numeric, isNum := body["size"].(json.Number); isNum {
			size, sizeErr = numeric.Int64()
		}
	}
	if sizeErr != nil {
		s.writeError(w, http.StatusBadRequest, "缺少有效的檔案大小。")
		return
	}
	mediaType, verr := validateUpload(filename, textValue(body["content_type"]), size)
	if verr != nil {
		s.writeUploadRejection(w, verr)
		return
	}
	directory := s.uploadDirectory()
	if directory == "" {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	session, createErr := s.uploads.Create(videoID, owner, filename, mediaType, size, directory)
	if createErr != nil {
		var uploadErr *media.UploadError
		if errors.As(createErr, &uploadErr) {
			writeJSON(w, uploadErr.Status, map[string]any{"error": uploadErr.Message})
			return
		}
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"upload": session.Payload(time.Now())})
}

// apiUploadStatus is GET /api/videos/{id}/uploads/{upload}.
func (s *Server) apiUploadStatus(w http.ResponseWriter, r *http.Request, videoID, uploadID string) {
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return
	}
	if s.uploads == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個上傳工作；它可能已完成或已過期。")
		return
	}
	session := s.uploads.Get(uploadID, videoID, owner)
	if session == nil {
		if r.URL.Query().Get("include_finalizing") == "1" {
			finalizing, err := s.uploads.FinalizingAudioStatus(uploadID, videoID, owner)
			if err != nil {
				s.storeFailure(w, err)
				return
			}
			if finalizing != nil {
				writeJSON(w, http.StatusOK, map[string]any{"upload": finalizing})
				return
			}
		}
		s.writeError(w, http.StatusNotFound, "找不到這個上傳工作；它可能已完成或已過期。")
		return
	}
	payload := session.Status(s.uploads.NowTime())
	if payload == nil {
		w.Header().Set("Connection", "close")
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "上傳工作已過期，請重新開始。"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"upload": payload})
}

// apiAppendUpload is PUT /api/videos/{id}/uploads/{upload}: append one chunk.
func (s *Server) apiAppendUpload(w http.ResponseWriter, r *http.Request, videoID, uploadID string) {
	length, err := strconv.ParseInt(strings.TrimSpace(r.Header.Get("Content-Length")), 10, 64)
	if err != nil {
		w.Header().Set("Connection", "close")
		writeJSON(w, http.StatusLengthRequired, map[string]any{"error": "上傳區塊缺少有效的 Content-Length。"})
		return
	}
	if length <= 0 {
		w.Header().Set("Connection", "close")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "上傳區塊是空的。"})
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	drained := true
	video, vErr := s.ownedVideo(r, videoID)
	if vErr != nil {
		s.storeFailure(w, vErr)
		return
	}
	if video == nil {
		drained = drainUploadBody(r, length)
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "找不到這部影片。"})
		if !drained {
			w.Header().Set("Connection", "close")
		}
		return
	}
	if s.uploads == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "找不到這個上傳工作；它可能已完成或已過期。"})
		return
	}
	session := s.uploads.Get(uploadID, videoID, owner)
	if session == nil {
		drained = drainUploadBody(r, length)
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "找不到這個上傳工作；它可能已完成或已過期。"})
		if !drained {
			w.Header().Set("Connection", "close")
		}
		return
	}
	offset, offsetErr := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("offset")), 10, 64)
	if offsetErr != nil {
		drained = drainUploadBody(r, length)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少有效的上傳位置。"})
		if !drained {
			w.Header().Set("Connection", "close")
		}
		return
	}
	if offset < 0 {
		drained = drainUploadBody(r, length)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "上傳位置不正確。"})
		if !drained {
			w.Header().Set("Connection", "close")
		}
		return
	}
	_, appendErr := session.Append(offset, length, r.Body)
	if appendErr != nil {
		var uploadErr *media.UploadError
		if errors.As(appendErr, &uploadErr) {
			payload := map[string]any{"error": uploadErr.Message}
			if uploadErr.HasOff {
				payload["offset"] = uploadErr.Offset
			}
			drained = drainUploadBody(r, length)
			writeJSON(w, uploadErr.Status, payload)
			if !drained {
				w.Header().Set("Connection", "close")
			}
			return
		}
		w.Header().Set("Connection", "close")
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "上傳中斷，請從目前位置續傳。"})
		return
	}
	payload := session.Status(s.uploads.NowTime())
	if payload == nil {
		w.Header().Set("Connection", "close")
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "上傳工作已過期，請重新開始。"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"upload": payload})
}

// apiCompleteUpload is POST /api/videos/{id}/uploads/{upload}/complete: commit
// the assembled file as the video's new media.
func (s *Server) apiCompleteUpload(w http.ResponseWriter, r *http.Request, videoID, uploadID string) {
	owner, ok := s.requireUploadVideo(w, r, videoID)
	if !ok {
		return
	}
	if s.uploads == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個上傳工作；它可能已完成或已過期。")
		return
	}
	options, ok := s.readUploadOptions(w, r)
	if !ok {
		return
	}
	session, err := s.uploads.Take(uploadID, videoID, owner)
	if err != nil {
		var uploadErr *media.UploadError
		if errors.As(err, &uploadErr) {
			writeJSON(w, uploadErr.Status, map[string]any{"error": uploadErr.Message})
			return
		}
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if session == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個上傳工作；它可能已完成或已過期。")
		return
	}
	updated, job, finalErr := s.finalizeUpload(r, videoID, owner, session.SessionPath(), session.Filename, session.MediaType, options)
	if finalErr != nil {
		_ = os.Remove(session.SessionPath())
	}
	if media.AudioContentType(session.Filename) != "" {
		if err := s.uploads.FinishAudioUpload(session); err != nil {
			s.logger.Warn("無法清理音檔完成紀錄", "upload_id", uploadID, "error", err)
		}
	}
	if finalErr != nil {
		s.writeUploadRejection(w, finalErr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"video": updated, "job": job})
}

// apiCancelUpload is DELETE /api/videos/{id}/uploads/{upload}.
func (s *Server) apiCancelUpload(w http.ResponseWriter, r *http.Request, videoID, uploadID string) {
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if s.uploads == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個上傳工作；它可能已完成或已過期。")
		return
	}
	removed, cancelErr := s.uploads.Cancel(uploadID, videoID, owner)
	if cancelErr != nil {
		var refusal *media.UploadError
		if errors.As(cancelErr, &refusal) {
			s.writeError(w, refusal.Status, refusal.Message)
			return
		}
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !removed {
		s.writeError(w, http.StatusNotFound, "找不到這個上傳工作。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
}

// finalizeUpload validates the recording, swaps it in, and optionally queues the
// pipeline. The selection is validated before the swap so a bad request changes
// nothing.
func (s *Server) finalizeUpload(r *http.Request, videoID, owner, temporary, filename, mediaType string, options processingOptions) (map[string]any, map[string]any, error) {
	ctx := r.Context()
	query := options.query
	params := map[string]any{"review_rounds": options.reviewRounds}
	store.PinCorrectionPasses(params, options.correctionPasses)
	autoProcess := firstQueryValue(query, "auto_process") == "1" || firstQueryValue(query, "auto_process") == "true"
	if autoProcess && !s.autoProcessReady(ctx) {
		autoProcess = false
	}
	selection := options.selection
	switcher := s.mediaSwitcher()
	var durationMS int64
	if media.AudioContentType(filename) != "" {
		audio, err := media.ValidateAudio(ctx, temporary, filename)
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return nil, nil, rejectUpload(http.StatusServiceUnavailable, "讀取音檔需要安裝 FFmpeg 與 FFprobe。")
			}
			return nil, nil, rejectUpload(http.StatusUnsupportedMediaType, "無法讀取音檔，請確認檔案完整且為 MP3、M4A 或 WAV。")
		}
		durationMS = audio.DurationMS
		switcher.Audio = &audio
		// Once validation succeeds, finish publishing this recording and its
		// job even if the client loses the completion response. Storage.Save
		// already runs with its own transfer timeout.
		ctx = context.WithoutCancel(ctx)
	} else {
		var probed bool
		probeCtx, cancel := context.WithTimeout(ctx, time.Minute)
		durationMS, probed = speech.ProbeDurationMS(probeCtx, temporary)
		cancel()
		if !probed {
			return nil, nil, rejectUpload(http.StatusServiceUnavailable, "讀取影片片長需要安裝 ffprobe。")
		}
	}
	updated, err := switcher.Switch(ctx, videoID, temporary, filename, mediaType, map[string]any{
		"duration_ms": durationMS,
		"source_url":  nil,
	}, &owner)
	if err != nil {
		if err == media.ErrVideoMissing {
			return nil, nil, rejectUpload(http.StatusNotFound, "找不到這部影片。")
		}
		return nil, nil, err
	}
	var job map[string]any
	if autoProcess {
		if len(selection) > 0 {
			if replaced, updateErr := s.store.UpdateLanguage(ctx, videoID, selection, &owner); updateErr == nil && replaced != nil {
				updated = replaced
			}
		}
		summary := ""
		if len(selection) > 0 {
			params["language"] = selection
			summary, _ = store.SummaryLanguageSelection(selection)
		}
		snapshot, snapErr := s.store.CorrectionSnapshot(ctx, owner)
		if snapErr != nil {
			return nil, nil, snapErr
		}
		created, createErr := s.store.CreateJob(ctx, store.JobOptions{
			VideoID: videoID, Language: summary, AutoProcess: true, Owner: &owner,
			Kind: "pipeline", Params: params, Corrections: snapshot,
		})
		if createErr != nil {
			return nil, nil, createErr
		}
		job = created
		if created != nil {
			s.startJob(created)
		}
	}
	return updated, job, nil
}

// writeUploadRejection renders a refused upload with its own status code.
// Unclassified failures are internal errors: echoing err.Error() would leak
// SQL and filesystem details (including temp paths) to the client.
func (s *Server) writeUploadRejection(w http.ResponseWriter, err error) {
	var rejected *uploadRejected
	if errors.As(err, &rejected) {
		s.writeError(w, rejected.Status, rejected.Message)
		return
	}
	s.logger.Warn("上傳流程失敗", "error", store.Redact(err.Error()))
	s.writeError(w, http.StatusInternalServerError, MessageInternal)
}

// uploadDirectory is where in-flight chunk files and one-shot uploads land.
func (s *Server) uploadDirectory() string {
	if strings.TrimSpace(s.dataDir) != "" {
		return s.dataDir
	}
	return strings.TrimSpace(os.Getenv("VIDORA_DATA_DIR"))
}

// drainUploadBody reads a rejected chunk back so the client sees the response
// instead of a reset connection.
func drainUploadBody(r *http.Request, length int64) bool {
	limit := int64(uploadDrainBytes)
	if chunk := configuredChunkSize(); chunk > limit {
		limit = chunk
	}
	remaining := length
	if remaining > limit {
		remaining = limit
	}
	buffer := make([]byte, 65536)
	for remaining > 0 {
		read, err := r.Body.Read(buffer[:minInt(int64(len(buffer)), remaining)])
		remaining -= int64(read)
		if err != nil {
			return false
		}
	}
	return length <= limit
}

// copyExactly streams exactly length bytes, reporting the shortfall.
func copyExactly(target *os.File, body io.Reader, length int64) (int64, error) {
	buffer := make([]byte, 1024*1024)
	var written int64
	for written < length {
		want := int64(len(buffer))
		if remaining := length - written; remaining < want {
			want = remaining
		}
		read, err := body.Read(buffer[:want])
		if read > 0 {
			if _, writeErr := target.Write(buffer[:read]); writeErr != nil {
				return written, writeErr
			}
			written += int64(read)
		}
		if err != nil {
			if err == io.EOF {
				return written, nil
			}
			return written, err
		}
	}
	return written, nil
}

// safeBasename is Path(...).name[:180]: strip any directory and clamp the name.
func safeBasename(value, fallback string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		trimmed = fallback
	}
	base := filepath.Base(filepath.Clean("/" + trimmed))
	if base == "" || base == "/" || base == "." {
		base = fallback
	}
	// 截斷以 rune 計（Python 的 name[:180] 切的是字元）：byte 切片會把
	// 多位元組字元切成非法 UTF-8 檔名。
	if runes := []rune(base); len(runes) > 180 {
		base = string(runes[:180])
	}
	return base
}

func minInt(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// firstQueryValue is query.get(name, [""])[0].
func firstQueryValue(query url.Values, name string) string {
	if values, ok := query[name]; ok && len(values) > 0 {
		return values[0]
	}
	return ""
}

// chatAvailable reports whether a chat provider is configured, which is what
// auto_process needs before it can queue a pipeline.
func (s *Server) chatAvailable() bool {
	return s.chatReady(context.Background())
}

// chatReady is chatAvailable for a request: the live provider chain, so a
// service saved in the administrator interface counts as soon as it is saved.
func (s *Server) chatReady(ctx context.Context) bool {
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return false
	}
	return ai.HasAPIKey(provider)
}

// transcriptionReady reports whether speech can be transcribed now. The
// startup flag only sees the environment; a transcription service saved later
// in the administrator interface is found through the live provider chain.
func (s *Server) transcriptionReady(ctx context.Context) bool {
	if s.transcriptionAvailable {
		return true
	}
	provider, err := s.transcriptionProvider(ctx)
	if err != nil {
		return false
	}
	return ai.HasAPIKey(provider)
}

// aiReady is the published ai_available: the startup flag or a chat service
// configured since.
func (s *Server) aiReady(ctx context.Context) bool {
	return s.aiAvailable || s.chatReady(ctx)
}

// autoProcessReady reports whether an upload or URL import can queue the
// whole pipeline (transcription, translation, chapters and summary) at once.
func (s *Server) autoProcessReady(ctx context.Context) bool {
	return s.transcriptionReady(ctx) && s.chatReady(ctx)
}
