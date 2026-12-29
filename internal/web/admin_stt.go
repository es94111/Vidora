package web

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/sttdata"
)

const sttConflict = "影片、字幕或校對紀錄已更新，請重新載入後再核對。"

type reviewSample struct {
	sttdata.Sample
	Review store.STTReview `json:"review"`
}

func (s *Server) adminSTT(w http.ResponseWriter, r *http.Request, suffix, owner string) {
	ctx := r.Context()
	q := r.URL.Query()
	if suffix == "stt" {
		offset, err := strconv.Atoi(q.Get("offset"))
		if q.Has("offset") && (err != nil || offset < 0) {
			s.writeError(w, 400, adminBodyMessage)
			return
		}
		videos, err := s.store.ListVideos(ctx, store.LibraryQuery{Owner: &owner, Search: q.Get("q"), Limit: 101, Offset: offset})
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		items := []map[string]any{}
		for _, v := range videos[:min(len(videos), 100)] {
			if textValue(v["media_key"]) != "" && numberOf(v["segment_count"]) > 0 {
				items = append(items, map[string]any{"id": v["id"], "title": v["title"], "duration_ms": numberOf(v["duration_ms"])})
			}
		}
		provider, err := s.transcriptionProvider(ctx)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"videos": items, "more": len(videos) > 100, "model": provider.Model,
			"local": ai.IsLocalMLX(provider.Model) && ai.LocalMLXEndpoint(provider.BaseURL) && ai.HasAPIKey(provider)})
		return
	}
	id := q.Get("video_id")
	video, err := s.store.GetVideo(ctx, id, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil || textValue(video["media_key"]) == "" {
		s.writeError(w, 404, messageVideoNotFound)
		return
	}
	source, revision := numberOf(video["current_source_version"]), numberOf(video["current_subtitle_revision"])
	rows, model, raw, err := s.store.STTSource(ctx, id, owner, source)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	reviews, err := s.store.STTReviews(ctx, id, owner, source)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	samples := []reviewSample{}
	for _, line := range sttdata.Candidates(id, source, rows, numberOf(video["duration_ms"])) {
		review, ok := reviews[line.ID]
		if !ok {
			review = store.STTReview{ID: line.ID, Status: "pending"}
		}
		samples = append(samples, reviewSample{line, review})
	}
	switch {
	case r.Method == http.MethodPut:
		body, ok := readJSONObject(w, r, adminJSONLimit, true)
		if !ok {
			return
		}
		key, _ := body["id"].(string)
		index := slices.IndexFunc(samples, func(item reviewSample) bool { return item.ID == key })
		if index < 0 {
			s.writeError(w, 409, sttConflict)
			return
		}
		line := samples[index]
		version, ok := strictInteger(body["revision"])
		if !ok || version != line.Review.Revision {
			s.writeError(w, 409, sttConflict)
			return
		}
		status, _ := body["status"].(string)
		transcript, _ := body["text"].(string)
		transcript = strings.TrimSpace(transcript)
		lang, _ := body["language"].(string)
		hasWords := strings.IndexFunc(transcript, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
		if !slices.Contains([]string{"approved", "rejected", "pending"}, status) ||
			utf8.RuneCountInString(transcript) > 2000 || strings.Contains(transcript, "<|") || strings.ContainsRune(transcript, 0) ||
			(status == "approved" && (!hasWords || lang == "")) ||
			(lang != "" && !slices.Contains(strings.Fields("ar de el en es fr it ja ko nl pl pt vi zh"), lang)) {
			s.writeError(w, 400, "請核對原音、選擇語言並填寫逐字稿，最多 2,000 字。")
			return
		}
		review := store.STTReview{ID: key, Status: status, Text: transcript, Language: lang, Revision: version}
		err = s.store.SaveSTTReview(ctx, id, owner, source, revision, line.Start, line.End, review)
		if errors.Is(err, store.ErrStaleCorrection) || errors.Is(err, store.ErrNotFound) {
			s.writeError(w, 409, sttConflict)
			return
		}
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		review.Revision++
		writeJSON(w, 200, review)
	case suffix == "stt/export":
		s.exportSTT(w, r, owner, video, samples)
	default:
		writeJSON(w, 200, map[string]any{"samples": samples, "raw": raw, "model": model, "source_version": source})
	}
}

// Build the ZIP on disk before sending headers. A failed cut must never leave
// the reviewer with an apparently successful but incomplete training set.
func (s *Server) exportSTT(w http.ResponseWriter, r *http.Request, owner string, video map[string]any, samples []reviewSample) {
	approved := slices.DeleteFunc(samples, func(item reviewSample) bool { return item.Review.Status != "approved" })
	if len(approved) == 0 {
		s.writeError(w, 422, "請至少聽寫確認一句再匯出。")
		return
	}
	if s.mediaStorage() == nil || !speech.HasFFmpeg() {
		s.writeError(w, 503, "匯出需要影片儲存服務與 FFmpeg。")
		return
	}
	mediaPath, cleanup, err := s.jobMedia("vidora-stt-export-", video)
	if err != nil {
		s.writeError(w, 502, "讀取影片失敗，請稍後再試。")
		return
	}
	defer cleanup()
	file, err := os.CreateTemp(filepath.Dir(mediaPath), "training-*.zip")
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	defer file.Close()
	id := textOf(video["id"])
	group := fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
	if err := sttZip(r.Context(), file, mediaPath, group, approved); err != nil {
		s.writeError(w, 500, "音訊擷取失敗，請確認原片長度與音軌。")
		return
	}
	// A source switch or a revoked review during a long export invalidates this file.
	current, err := s.store.GetVideo(r.Context(), id, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	source := numberOf(video["current_source_version"])
	if current == nil || numberOf(current["current_source_version"]) != source || numberOf(current["current_subtitle_revision"]) != numberOf(video["current_subtitle_revision"]) {
		s.writeError(w, 409, sttConflict)
		return
	}
	reviews, err := s.store.STTReviews(r.Context(), id, owner, source)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	for _, sample := range approved {
		if reviews[sample.ID] != sample.Review {
			s.writeError(w, 409, sttConflict)
			return
		}
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=vidora-stt-%s.zip", group[:12]))
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(w, io.NewSectionReader(file, 0, size))
}

func sttZip(ctx context.Context, dest io.Writer, mediaPath, group string, samples []reviewSample) error {
	archive := zip.NewWriter(dest)
	temp := filepath.Join(filepath.Dir(mediaPath), "sample.wav")
	var manifest strings.Builder
	enc := json.NewEncoder(&manifest)
	for _, sample := range samples {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := speech.ExtractClip(ctx, mediaPath, temp, float64(sample.Start)/1000, float64(sample.End)/1000); err != nil {
			return err
		}
		audio, err := os.ReadFile(temp)
		if err != nil {
			return err
		}
		// PCM16 mono has 32 bytes/ms. Allow only rounding or a small encoder delay.
		if int64(len(audio)) < (sample.End-sample.Start-100)*32 {
			return errors.New("short audio")
		}
		path := "audio/" + sample.ID + ".wav"
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err = entry.Write(audio); err != nil {
			return err
		}
		if err := enc.Encode(map[string]any{"audio": path, "text": sample.Review.Text, "language": sample.Review.Language,
			"video_group": group, "start_ms": sample.Start, "end_ms": sample.End, "transcript_mode": "verbatim", "approved": true}); err != nil {
			return err
		}
	}
	entry, err := archive.Create("manifest.jsonl")
	if err != nil {
		return err
	}
	if _, err = io.WriteString(entry, manifest.String()); err != nil {
		return err
	}
	return archive.Close()
}
