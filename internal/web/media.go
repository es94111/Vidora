package web

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/media"
)

// Playing back and downloading stored media. The originals and the derived
// MP4 redirect to a presigned URL when the backend can mint one and stream
// through media.ServeObject otherwise; ServeObject owns range handling and
// the periodic authorization re-check on the proxy path.

// derivedSourceID is the 64-hex artifact id the caches publish in their URLs.
var derivedSourceID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// mediaStorage returns the configured object store, or nil.
func (s *Server) mediaStorage() media.Storage { return s.storage }

// presignedMediaTTL bounds how long a minted direct-playback URL stays
// usable. It only has to outlive one playback session's seeks; a player
// that outlives it re-requests the media route and gets a fresh URL.
const presignedMediaTTL = 10 * time.Minute

// redirectToPresigned answers an already-authorized media request with a
// redirect to a short-lived presigned URL, so the browser fetches the
// bytes — range requests included — straight from the object store and
// the server never proxies video traffic. It reports false when the
// backend cannot presign (local storage) or minting fails, and the
// caller falls back to proxy streaming; authorization semantics do not
// change, because only a request that passed the route's own checks
// reaches this point and the URL itself expires.
func (s *Server) redirectToPresigned(w http.ResponseWriter, r *http.Request, storage media.Storage, key string) bool {
	// Only GET may redirect: the minted signature covers GET, and a 307
	// would preserve a HEAD request's method straight into a signature
	// mismatch. HEAD keeps the proxy path, which answers from the same
	// authorization checks. An explicit ?proxy=1 also stays on the proxy:
	// the players' frame-capture flows ask for it when a cross-origin
	// load tainted their canvas (see the playback configurators), and it
	// is the compatibility escape hatch if a bucket rejects direct
	// playback for any other reason. Neither case widens authorization —
	// both run only after the route's own checks passed.
	if r.Method != http.MethodGet || r.URL.Query().Get("proxy") == "1" {
		return false
	}
	presigner, ok := storage.(media.Presigner)
	if !ok {
		return false
	}
	direct, err := presigner.PresignedGetURL(key, presignedMediaTTL)
	if err != nil {
		s.logger.Warn("無法產生預簽播放網址，改用代理串流", "error", err)
		return false
	}
	http.Redirect(w, r, direct, http.StatusTemporaryRedirect)
	return true
}

// streamOriginOf names the origin presigned URLs for the current storage
// point at ("" when the backend cannot presign), for the playback
// payload's preconnect hint.
func (s *Server) streamOriginOf() string {
	reporter, ok := s.mediaStorage().(media.OriginReporter)
	if !ok {
		return ""
	}
	return reporter.StreamOrigin()
}

// apiPlayback returns the playback status, preparing the MP4 copy on demand.
func (s *Server) apiPlayback(w http.ResponseWriter, r *http.Request, videoID string) {
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil || textOf(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, "找不到影片檔案。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playback": s.playbackPayload(video, "", true)})
}

// apiStoryboards returns the hover-preview status, preparing the sheet on demand.
func (s *Server) apiStoryboards(w http.ResponseWriter, r *http.Request, videoID string) {
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil || textOf(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, "找不到影片檔案。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"storyboard": s.storyboardPayload(video, "", true)})
}

// playbackPayload mirrors _playback_payload: the derived status plus the three
// URLs the player polls and plays. An empty prefix means the owner's own
// routes; a guest prefix keeps every URL under the share link.
//
// The copy's URL keeps the historical name "webm_url" so players built for the
// WebM copy keep working; it now points at the H.264/AAC MP4 copy, and
// "mime_type" says so.
//
// A file recorded as directly playable (an H.264/AAC MP4) is reported as a
// ready copy whose URL is the original itself, so every player — including
// ones that only know the WebM contract — plays the original and no copy is
// ever encoded for it.
func (s *Server) playbackPayload(video map[string]any, prefix string, prepare bool) map[string]any {
	videoID := textOf(video["id"])
	mediaKey := textOf(video["media_key"])
	private := prefix == ""
	if private {
		prefix = fmt.Sprintf("/media/%s/", videoID)
	}
	payload := map[string]any{
		"webm_url": prefix + "playback/" + s.playbackSourceID(video) + media.PlaybackExtension,
		"direct":   false,
	}
	if origin := s.streamOriginOf(); origin != "" {
		// The media route redirects playback to this origin when the
		// backend presigns; telling the player lets it preconnect before
		// the first byte is needed.
		payload["stream_origin"] = origin
	}
	if private {
		payload["original_url"] = fmt.Sprintf("/media/%s?v=%s", videoID, quote(mediaKey))
		payload["status_url"] = fmt.Sprintf("/api/videos/%s/playback", videoID)
	} else {
		payload["original_url"] = prefix + "media"
		payload["status_url"] = prefix + "playback"
	}
	if video["media_web_playable"] == true {
		mimeType := textOf(video["media_type"])
		if mimeType == "" {
			mimeType = "video/mp4"
		}
		payload["direct"] = true
		payload["webm_url"] = payload["original_url"]
		payload["source_id"] = s.playbackSourceID(video)
		payload["state"] = media.StateReady
		payload["mime_type"] = mimeType
		payload["retry_after"] = 0
	} else if s.playback != nil {
		for key, value := range derivedStatusPayload(s.playback.Describe(mediaKey, sourceVersion(video), prepare)) {
			payload[key] = value
		}
	} else {
		for key, value := range derivedStatusPayload(media.DerivedStatus{
			SourceID: s.playbackSourceID(video), State: "failed", Error: "playback cache unavailable",
		}) {
			payload[key] = value
		}
	}
	if textOf(video["media_kind"]) == "audio" {
		backgroundPrefix := ""
		if !private {
			backgroundPrefix = prefix
		}
		payload["media_kind"] = "audio"
		payload["background"] = audioBackgroundFor(textOf(video["audio_background"]), backgroundPrefix)
	} else if private {
		payload["storyboard"] = s.storyboardPayload(video, "", false)
	} else {
		payload["storyboard"] = s.storyboardPayload(video, prefix, false)
	}
	return payload
}

// storyboardPayload mirrors _storyboard_payload: the sprite is only advertised
// once it exists, because the player must not request a missing image.
func (s *Server) storyboardPayload(video map[string]any, prefix string, prepare bool) map[string]any {
	videoID := textOf(video["id"])
	private := prefix == ""
	if private {
		prefix = fmt.Sprintf("/media/%s/", videoID)
	}
	var status media.DerivedStatus
	if s.storyboards != nil {
		duration := float64(numberOf(video["duration_ms"])) / 1000
		status = s.storyboards.Describe(textOf(video["media_key"]), sourceVersion(video), duration, prepare)
	} else {
		status = media.DerivedStatus{State: "failed"}
	}
	statusURL := fmt.Sprintf("/api/videos/%s/storyboards", videoID)
	if !private {
		statusURL = prefix + "storyboards"
	}
	payload := map[string]any{
		"state":       status.State,
		"retry_after": status.RetryAfter,
		"status_url":  statusURL,
	}
	if status.State != "ready" {
		return payload
	}
	payload["url"] = prefix + "storyboards/" + status.SourceID + ".jpg"
	payload["cols"] = media.StoryboardColumns
	payload["rows"] = media.StoryboardRows
	payload["frames"] = media.StoryboardColumns * media.StoryboardRows
	payload["tile_width"] = media.StoryboardTileWidth
	payload["tile_height"] = media.StoryboardTileHeight
	payload["duration_ms"] = numberOf(video["duration_ms"])
	return payload
}

// playbackSourceID is the artifact id a ready MP4 copy would carry.
func (s *Server) playbackSourceID(video map[string]any) string {
	if s.playback == nil {
		return ""
	}
	return s.playback.SourceID(textOf(video["media_key"]), sourceVersion(video))
}

func derivedStatusPayload(status media.DerivedStatus) map[string]any {
	payload := map[string]any{
		"source_id":   status.SourceID,
		"state":       status.State,
		"retry_after": status.RetryAfter,
	}
	if status.MimeType != "" {
		payload["mime_type"] = status.MimeType
	}
	if status.Error != "" {
		payload["error"] = status.Error
	}
	if status.State == media.StatePreparing {
		payload["progress"] = status.Progress
	}
	return payload
}

// sourceVersion is current_source_version, the revision the caches key on.
func sourceVersion(video map[string]any) int64 { return numberOf(video["current_source_version"]) }

// mediaRoutes dispatches /media/*.
func (s *Server) mediaRoutes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/media/")
	segments := strings.Split(path, "/")
	switch len(segments) {
	case 1:
		if segments[0] == "" {
			s.notFound(w, r)
			return
		}
		s.serveMedia(w, r, segments[0], queryFlag(r, "download"))
	case 2:
		switch segments[1] {
		case "poster.jpg":
			s.servePoster(w, r, segments[0])
		default:
			s.notFound(w, r)
		}
	case 3:
		switch segments[1] {
		case "playback":
			name := strings.TrimSuffix(segments[2], ".mp4")
			if !strings.HasSuffix(segments[2], ".mp4") || !derivedSourceID.MatchString(name) {
				s.notFound(w, r)
				return
			}
			s.servePlaybackCopy(w, r, segments[0], name)
		case "storyboards":
			name := strings.TrimSuffix(segments[2], ".jpg")
			if !strings.HasSuffix(segments[2], ".jpg") || !derivedSourceID.MatchString(name) {
				s.notFound(w, r)
				return
			}
			s.serveStoryboard(w, r, segments[0], name)
		default:
			s.notFound(w, r)
		}
	default:
		s.notFound(w, r)
	}
}

// serveMedia streams the stored original. Without ?download=1 the browser is
// allowed to play it inline.
func (s *Server) serveMedia(w http.ResponseWriter, r *http.Request, videoID string, download bool) {
	storage := s.mediaStorage()
	if storage == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil || textOf(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, "找不到影片檔案。")
		return
	}
	filename := ""
	if download {
		fallback := textOf(video["title"]) + ".mp4"
		if stored := textOf(video["filename"]); stored != "" {
			fallback = stored
		}
		filename = safeFilename(fallback)
	} else if s.redirectToPresigned(w, r, storage, textOf(video["media_key"])) {
		// Inline playback on a presign-capable backend goes straight to
		// the object store. Downloads keep the proxy path: only it can
		// set the attachment filename.
		return
	}
	mimeType := textOf(video["media_type"])
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	media.ServeObject(w, r, storage, media.ServeOptions{
		Key:      textOf(video["media_key"]),
		MimeType: mimeType,
		Filename: filename,
		Allowed:  s.mediaStillCurrent(video),
		ErrorWriter: func(w http.ResponseWriter, status int, message string) {
			s.writeError(w, status, message)
		},
	})
}

// playbackCopyTarget names where a ready copy's bytes are proxied from
// when the presigned redirect does not answer (HEAD, ?proxy=1, or a
// minting failure): the local file when it exists, otherwise the
// object-store mirror — a ready copy may live only as its mirror after
// local eviction, or on an instance that never encoded it.
func (s *Server) playbackCopyTarget(sourceID string) (media.Storage, string) {
	if s.playback.LocalCopyExists(sourceID) {
		return &media.LocalStorage{Root: s.playback.Root()}, sourceID + media.PlaybackExtension
	}
	return s.mediaStorage(), media.CopyObjectKey(sourceID)
}

// servePlaybackCopy streams the derived MP4, refusing a URL for a superseded
// source.
func (s *Server) servePlaybackCopy(w http.ResponseWriter, r *http.Request, videoID, sourceID string) {
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil || textOf(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, "找不到影片檔案。")
		return
	}
	if s.playback == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	revision := sourceVersion(video)
	status := s.playback.Describe(textOf(video["media_key"]), revision, true)
	if status.SourceID != sourceID {
		s.writeError(w, http.StatusConflict, "影片來源已變更，請重新載入播放器。")
		return
	}
	if status.State != "ready" {
		if status.State == "failed" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"playback": derivedStatusPayload(status)})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"playback": derivedStatusPayload(status)})
		return
	}
	// A copy mirrored to an object-storage backend streams straight from
	// there, exactly like a directly playable original. When the
	// redirect does not answer, the proxy serves the local file, or the
	// mirror object itself when the local copy was evicted.
	if key, ok := s.playback.PublishedKey(sourceID, status.MimeType); ok {
		if s.redirectToPresigned(w, r, s.mediaStorage(), key) {
			return
		}
	}
	target, targetKey := s.playbackCopyTarget(sourceID)
	media.ServeObject(w, r, target, media.ServeOptions{
		Key:          targetKey,
		MimeType:     status.MimeType,
		CacheControl: "private, max-age=0, must-revalidate",
		Allowed:      s.mediaStillCurrent(video),
		ErrorWriter: func(w http.ResponseWriter, status int, message string) {
			s.writeError(w, status, message)
		},
	})
}

// serveStoryboard streams the sprite sheet, preparing it on demand.
func (s *Server) serveStoryboard(w http.ResponseWriter, r *http.Request, videoID, sourceID string) {
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil || textOf(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, "找不到影片檔案。")
		return
	}
	if s.storyboards == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	revision := sourceVersion(video)
	duration := float64(numberOf(video["duration_ms"])) / 1000
	status := s.storyboards.Describe(textOf(video["media_key"]), revision, duration, true)
	if status.SourceID != sourceID {
		s.writeError(w, http.StatusConflict, "影片來源已變更，請重新載入播放器。")
		return
	}
	if status.State != "ready" {
		writeJSON(w, http.StatusAccepted, map[string]any{"storyboard": s.storyboardPayload(video, "", true)})
		return
	}
	media.ServeObject(w, r, &media.LocalStorage{Root: s.storyboards.Root()}, media.ServeOptions{
		Key:          sourceID + media.StoryboardExtension,
		MimeType:     media.StoryboardMimeType,
		CacheControl: "private, max-age=86400",
		ErrorWriter: func(w http.ResponseWriter, status int, message string) {
			s.writeError(w, status, message)
		},
	})
}

// posterURL is where the library finds a recording's still frame, or "" when it
// can have none. The version keeps a browser from showing the frame of a file
// that has since been replaced.
func posterURL(video map[string]any) string {
	if textOf(video["media_key"]) == "" || textOf(video["media_kind"]) == "audio" ||
		numberOf(video["duration_ms"]) <= 0 {
		return ""
	}
	return fmt.Sprintf("/media/%s/poster.jpg?v=%d", textOf(video["id"]), sourceVersion(video))
}

// servePoster sends the still frame, or 202 while it is being made.
func (s *Server) servePoster(w http.ResponseWriter, r *http.Request, videoID string) {
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil || posterURL(video) == "" {
		s.writeError(w, http.StatusNotFound, "這部影片沒有代表畫面。")
		return
	}
	if s.posters == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	status := s.posters.Describe(textOf(video["media_key"]), sourceVersion(video),
		float64(numberOf(video["duration_ms"]))/1000)
	switch status.State {
	case media.StateReady:
		media.ServeObject(w, r, &media.LocalStorage{Root: s.posters.Root()}, media.ServeOptions{
			Key:          s.posters.Name(status),
			MimeType:     status.MimeType,
			CacheControl: "private, max-age=604800",
			ErrorWriter: func(w http.ResponseWriter, status int, message string) {
				s.writeError(w, status, message)
			},
		})
	case media.StateBusy:
		w.Header().Set("Retry-After", strconv.FormatInt(status.RetryAfter, 10))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusAccepted)
	default:
		s.writeError(w, http.StatusNotFound, "這部影片沒有代表畫面。")
	}
}

// mediaStillCurrent stops a stream whose source was replaced or deleted while
// it was being read.
func (s *Server) mediaStillCurrent(video map[string]any) func() bool {
	videoID := textOf(video["id"])
	mediaKey := textOf(video["media_key"])
	revision := sourceVersion(video)
	owner := textOf(video["owner"])
	return func() bool {
		if s.store == nil {
			return false
		}
		current, err := s.store.GetVideo(context.Background(), videoID, &owner)
		if err != nil || current == nil {
			return false
		}
		return textOf(current["media_key"]) == mediaKey && sourceVersion(current) == revision
	}
}

// apiVideoItem returns one video with its cues, playback state and exports.
func (s *Server) apiVideoItem(w http.ResponseWriter, r *http.Request, videoID string) {
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return
	}
	owner := textOf(video["owner"])
	segments, err := s.store.ListSegments(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	cues, err := s.store.ListTranslationCues(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	payload := make(map[string]any, len(video)+4)
	for key, value := range video {
		payload[key] = value
	}
	payload["segments"] = segments
	payload["chinese_only"] = captions.ChineseTalk(segments)
	attachCaptionTimeline(payload, segments, cues, captions.BudgetFromSettings(settingsOf(video)))
	if len(cues) > 0 {
		payload["translation_cues"] = captions.WithGroupedSourceText(segments, cues)
	}
	payload["exports"] = []any{}
	if textOf(video["media_key"]) != "" {
		payload["playback"] = s.playbackPayload(video, "", false)
	} else {
		payload["playback"] = nil
	}
	writeJSON(w, http.StatusOK, map[string]any{"video": payload})
}

func attachCaptionTimeline(payload map[string]any, segments, cues []map[string]any, budget captions.SplitBudget) {
	// Keep playback-only times and page IDs out of all edit operations.
	rows, translations, repaired := captions.ReadableTimeline(segments, cues)
	if len(cues) == 0 && !repaired && captions.ChineseTalk(segments) {
		// The transcript is the subtitle track, so its own lines are cut to size.
		if lines := transcriptPages(rows, budget); len(lines) > len(rows) {
			payload["caption_timeline"] = map[string]any{"segments": lines, "translation_cues": []map[string]any{}, "repaired": false}
			return
		}
	}
	playback, paged := captions.PlaybackTranslations(rows, translations, budget)
	source, held := captions.PlaybackSources(rows, playback...)
	if repaired || paged || held {
		timeline := map[string]any{"segments": source, "translation_cues": playback, "repaired": repaired}
		if repaired && paged {
			// The editor seeks whole cues on the repaired clock, not their first page.
			timeline["seek_cues"] = translations
		}
		payload["caption_timeline"] = timeline
	}
}

// transcriptPages cuts the lines of a transcript to what a viewer can read at once. The
// page where a line begins keeps its ID, the others get temporary negative ones.
func transcriptPages(rows []map[string]any, budget captions.SplitBudget) []map[string]any {
	pages, _ := captions.PlaybackSplit(rows, nil, budget)
	pages, _ = captions.PlaybackSources(pages)
	pages = slices.Clone(pages)
	for i := range pages {
		pages[i] = maps.Clone(pages[i])
		pages[i]["word_timings"] = []any{} // they are in the stored rows
		if _, derived := pages[i]["id"].(string); derived {
			pages[i]["id"] = int64(-i)
		}
	}
	return pages
}

// safeFilename is _safe_filename: a unicode-safe, length-capped download name.
func safeFilename(value string) string {
	var builder strings.Builder
	lastUnderscore := false
	for _, char := range value {
		if unicode.IsLetter(char) || unicode.IsDigit(char) || char == '_' || char == '-' || char == '.' {
			builder.WriteRune(char)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			builder.WriteByte('_')
			lastUnderscore = true
		}
	}
	name := strings.Trim(builder.String(), "._")
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[:120])
	}
	if name == "" {
		return "video"
	}
	return name
}

// numberOf reads a SQLite integer column that may arrive as any numeric type.
func numberOf(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return parsed
		}
		if parsed, err := typed.Float64(); err == nil {
			return int64(parsed)
		}
		return 0
	case bool:
		if typed {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// quote percent-encodes a query value the way urllib.parse.quote(safe="") does.
func quote(value string) string {
	var builder strings.Builder
	for _, char := range []byte(value) {
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') ||
			(char >= '0' && char <= '9') || strings.ContainsRune("-._~", rune(char)) {
			builder.WriteByte(char)
			continue
		}
		builder.WriteString(fmt.Sprintf("%%%02X", char))
	}
	return builder.String()
}

// textOf reads a SQLite text column.
func textOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return ""
	}
}
