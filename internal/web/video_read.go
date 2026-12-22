package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/readingvoice"
)

// Reads of one video's derived state: its latest job, subtitle history, reading
// documents, layouts and candidate translations. Every one of them is scoped to
// the owner, so a video id from another account answers 404, never 403.

const messageVideoNotFound = "找不到這部影片。"

// requireOwnedVideo writes the shared 404 and reports false when the video is
// missing or belongs to somebody else.
func (s *Server) requireOwnedVideo(w http.ResponseWriter, r *http.Request, videoID string) (map[string]any, bool) {
	if !s.storeReady(w) {
		return nil, false
	}
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return nil, false
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return nil, false
	}
	return video, true
}

// videoGet serves GET below /api/videos/{id}/. Segments are the path parts after
// the id; an empty tail is the video itself, which the catalogue already owns.
func (s *Server) videoGet(w http.ResponseWriter, r *http.Request, videoID string, segments []string) {
	switch segments[0] {
	case "job":
		if len(segments) == 1 {
			s.apiVideoJob(w, r, videoID)
			return
		}
	case "notes":
		if len(segments) == 1 {
			s.apiVideoNotes(w, r, videoID)
			return
		}
	case "proofreading":
		if len(segments) == 1 {
			s.apiVideoProofreading(w, r, videoID)
			return
		}
	case "subtitle-revisions":
		switch len(segments) {
		case 1:
			s.apiVideoSubtitleRevisions(w, r, videoID)
			return
		case 2:
			s.apiVideoSubtitleRevision(w, r, videoID, segments[1])
			return
		}
	case "uploads":
		if len(segments) == 2 {
			s.apiUploadStatus(w, r, videoID, segments[1])
			return
		}
	case "exports":
		if len(segments) == 2 {
			s.apiServeExport(w, r, videoID, segments[1])
			return
		}
	case "reading":
		if len(segments) == 1 {
			s.apiVideoReading(w, r, videoID)
			return
		}
		if len(segments) == 2 && segments[1] == "voices" {
			s.apiReadingVoices(w, r, videoID)
			return
		}
	case "reading-versions":
		if len(segments) == 1 {
			s.apiVideoReadingVersions(w, r, videoID)
			return
		}
	case "translation-previews":
		if len(segments) == 2 {
			s.apiVideoTranslationPreview(w, r, videoID, segments[1])
			return
		}
	case "subtitle-layouts":
		switch len(segments) {
		case 1:
			s.apiSubtitleLayouts(w, r, videoID, false)
			return
		case 2:
			if segments[1] == "active" {
				s.apiSubtitleLayouts(w, r, videoID, true)
				return
			}
		}
	case "subtitle-layout":
		if len(segments) == 2 && (segments[1] == "active" || segments[1] == "history") {
			s.apiSubtitleLayoutHistory(w, r, videoID, segments[1])
			return
		}
	case "chapters":
		switch len(segments) {
		case 1:
			s.apiVideoChapters(w, r, videoID)
			return
		case 2:
			if segments[1] == "revisions" {
				s.apiVideoChapterRevisions(w, r, videoID)
				return
			}
		}
	case "chat":
		if len(segments) == 1 {
			s.apiVideoChat(w, r, videoID)
			return
		}
	case "captions":
		if len(segments) == 1 {
			s.apiVideoCaptions(w, r, videoID)
			return
		}
	case "bundle":
		if len(segments) == 1 {
			s.apiVideoBundle(w, r, videoID)
			return
		}
	case "download":
		if len(segments) == 1 {
			s.serveMedia(w, r, videoID, true)
			return
		}
	}
	s.notFound(w, r)
}

// apiVideoJob is GET /api/videos/{id}/job: the newest job for the video, or null.
func (s *Server) apiVideoJob(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	job, err := s.store.LatestJob(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// apiVideoSubtitleRevisions is GET /api/videos/{id}/subtitle-revisions.
func (s *Server) apiVideoSubtitleRevisions(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	revision, err := s.store.SubtitleRevision(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	versions, err := s.store.ListTranscriptVersions(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"current_revision": revision,
		"revisions":        versions,
	})
}

// apiVideoSubtitleRevision is GET /api/videos/{id}/subtitle-revisions/{version}.
func (s *Server) apiVideoSubtitleRevision(w http.ResponseWriter, r *http.Request, videoID, versionID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	version, err := s.store.GetTranscriptVersion(r.Context(), videoID, versionID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if version == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個字幕版本。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revision": version})
}

// readingType is one reading product: the stored kind and the title the
// interface shows. The order is the order the documents are listed in.
type readingType struct{ Kind, Title string }

// readingTypes is READING_TYPES from vidora/server.py.
var readingTypes = []readingType{
	{"intro_original", "原文簡介"},
	{"intro_zh", "中文簡介"},
	{"summary_full_original", "原文完整總結"},
	{"summary_full_zh", "中文完整總結"},
	{"summary_original", "原文總結"},
	{"summary_zh", "中文總結"},
	{"transcript_zh", "中文逐字稿"},
	{"transcript_bilingual", "雙語逐字稿"},
	{"transcript_original", "原文逐字稿"},
}

// isCompleteSummary reports the two kinds whose body has a structured format.
func isCompleteSummary(kind string) bool {
	return kind == "summary_full_original" || kind == "summary_full_zh"
}

// apiVideoReading is GET /api/videos/{id}/reading: every reading product, with
// the transcripts rebuilt from the live segments.
func (s *Server) apiVideoReading(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	segments, err := s.store.ListSegments(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	status, err := s.store.ReadingStatus(r.Context(), videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	documents, err := s.readingDocuments(r, videoID, &owner, segments)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	providers := s.readingSpeech.Providers(r.Context())
	invalid := make([]any, 0, 2)
	for _, document := range documents {
		if formatted, ok := document["format_error"].(bool); ok && formatted {
			invalid = append(invalid, document["kind"])
		}
		if available, _ := document["available"].(bool); available && (len(providers) > 0 || s.mediaStorage() != nil) {
			body := textOf(document["body"])
			if readingvoice.HasText(body, strings.HasPrefix(textOf(document["kind"]), "transcript_")) {
				document["speech_revision"] = readingvoice.Revision(body)
			}
		}
	}
	payload := map[string]any{
		"documents":            documents,
		"revision":             int64(0),
		"needs_update":         false,
		"stale_kinds":          []any{},
		"invalid_format_kinds": invalid,
	}
	if s.mediaStorage() != nil {
		payload["saved_speech"] = true
	}
	if len(providers) > 0 {
		payload["speech_providers"] = providers
		payload["speech_voice_choices"] = true
	}
	if status != nil {
		payload["revision"] = status["revision"]
		payload["needs_update"] = status["needs_update"]
		payload["stale_kinds"] = status["stale_kinds"]
	}
	writeJSON(w, http.StatusOK, payload)
}

// readingDocuments is _reading_documents: transcripts are rendered from the live
// segments, everything else comes from the stored asset.
func (s *Server) readingDocuments(r *http.Request, videoID string, owner *string,
	segments []map[string]any) ([]map[string]any, error) {
	return s.readingDocumentsFor(r.Context(), videoID, owner, segments, readingTypes)
}

func (s *Server) readingDocumentsFor(ctx context.Context, videoID string, owner *string,
	segments []map[string]any, types []readingType) ([]map[string]any, error) {
	var cues []map[string]any
	for _, reading := range types {
		if language, ok := strings.CutPrefix(reading.Kind, "transcript_"); ok && language != "original" {
			var err error
			cues, err = s.store.ListTranslationCues(ctx, videoID, owner)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	rows, projected, _ := captions.ReadableTimeline(segments, cues)
	return s.renderReadingDocuments(ctx, videoID, owner, rows, projected, types)
}

func (s *Server) renderReadingDocuments(ctx context.Context, videoID string, owner *string, segments, cues []map[string]any, types []readingType) ([]map[string]any, error) {
	var assets map[string]any
	grouped := captions.GroupedTranscript(segments, cues)
	documents := make([]map[string]any, 0, len(types))
	for _, reading := range types {
		if language, ok := strings.CutPrefix(reading.Kind, "transcript_"); ok {
			rows := segments
			if language != "original" {
				rows = grouped
			}
			rows = captions.ReadingRows(rows, language == "original")
			lines := make([]string, 0, len(rows))
			for _, segment := range rows {
				source := strings.TrimSpace(textOf(segment["source_text"]))
				translated := strings.TrimSpace(textOf(segment["translated_text"]))
				var text string
				switch language {
				case "original":
					text = source
				case "zh":
					text = translated
					if text == "" && source != "" {
						text = captions.MissingTranslation
					}
				default:
					fallback := translated
					if fallback == "" && source != "" {
						fallback = captions.MissingTranslation
					}
					text = strings.TrimSpace(strings.Join(nonEmpty(source, fallback), "\n"))
				}
				if text != "" {
					lines = append(lines, "["+captions.FormatTimestamp(numberOf(segment["start_ms"]), false)+"] "+text)
				}
			}
			documents = append(documents, map[string]any{
				"kind": reading.Kind, "title": reading.Title,
				"body": strings.Join(lines, "\n\n"), "available": len(lines) > 0,
				"generated_at": nil,
			})
			continue
		}
		if assets == nil {
			var err error
			assets, err = s.store.GetReadingAssets(ctx, videoID, owner)
			if err != nil {
				return nil, err
			}
		}
		rawBody := ""
		var generatedAt, sourceRevision, model any
		needsUpdate := false
		if asset, ok := assets[reading.Kind].(map[string]any); ok {
			rawBody = textOf(asset["body"])
			generatedAt = asset["updated_at"]
			sourceRevision = asset["source_revision"]
			model = asset["model"]
			needsUpdate, _ = asset["needs_update"].(bool)
		}
		body, valid := ai.NormalizeReadingAsset(reading.Kind, rawBody, true)
		document := map[string]any{
			"kind": reading.Kind, "title": reading.Title,
			"body": body, "available": body != "",
			"generated_at": generatedAt, "source_revision": sourceRevision,
			"model": model, "needs_update": needsUpdate,
			"format_valid":   valid || rawBody == "",
			"format_version": nil,
			"format_error":   rawBody != "" && !valid,
		}
		if valid && isCompleteSummary(reading.Kind) {
			document["format_version"] = 1
		}
		if model == nil {
			document["model"] = ""
		}
		documents = append(documents, document)
	}
	return documents, nil
}

// nonEmpty drops empty strings, matching the Python tuple comprehension.
func nonEmpty(values ...string) []string {
	kept := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" {
			kept = append(kept, value)
		}
	}
	return kept
}

// apiVideoReadingVersions is GET /api/videos/{id}/reading-versions: the stale
// reading products, with complete summaries normalised like the live ones.
func (s *Server) apiVideoReadingVersions(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	status, err := s.store.ReadingStatus(r.Context(), videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	versions, err := s.store.ListReadingAssetVersions(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	for _, version := range versions {
		kind := textOf(version["kind"])
		if !isCompleteSummary(kind) {
			continue
		}
		body, valid := ai.NormalizeReadingAsset(kind, version["body"], true)
		version["body"] = body
		version["format_error"] = !valid
	}
	payload := map[string]any{
		"revision":     int64(0),
		"needs_update": false,
		"stale_kinds":  []any{},
		"versions":     versions,
	}
	if status != nil {
		payload["revision"] = status["revision"]
		payload["needs_update"] = status["needs_update"]
		payload["stale_kinds"] = status["stale_kinds"]
	}
	writeJSON(w, http.StatusOK, payload)
}

// apiVideoTranslationPreview is GET /api/videos/{id}/translation-previews/{preview}:
// a candidate translation that was generated without touching live subtitles.
func (s *Server) apiVideoTranslationPreview(w http.ResponseWriter, r *http.Request, videoID, previewID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	preview, err := s.store.GetTranslationPreview(r.Context(), videoID, previewID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if preview == nil {
		s.writeError(w, http.StatusNotFound, messagePreviewNotFound)
		return
	}
	payload := map[string]any{"preview": preview}
	if items := translationComparisonItems(preview); len(items) > 0 {
		payload["comparison_items"] = items
	}
	writeJSON(w, http.StatusOK, payload)
}

// videoOwner resolves the caller's owner key after confirming the video exists,
// which is the order every per-video route answers in.
func (s *Server) videoOwner(w http.ResponseWriter, r *http.Request, videoID string) (string, bool) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return "", false
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return "", false
	}
	return owner, true
}

// revisionParam parses a numeric path segment the way the Python route does,
// answering 404 when it is not a number at all.
func revisionParam(w http.ResponseWriter, value string) (int64, bool) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": MessageNotFound})
		return 0, false
	}
	return parsed, true
}
