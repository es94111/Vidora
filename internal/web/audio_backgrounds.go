package web

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

const maxAudioBackgroundBytes = 8 << 20

type audioBackground struct {
	ID           string `json:"id"`
	Category     string `json:"category"`
	Name         string `json:"name"`
	ImageURL     string `json:"image_url"`
	ThumbnailURL string `json:"thumbnail_url"`
}

func presetBackground(id string) (audioBackground, bool) {
	for _, preset := range audioPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return audioBackground{}, false
}

func personalBackground(image store.AudioBackgroundImage) audioBackground {
	url := "/api/audio-backgrounds/" + image.ID + "/image"
	return audioBackground{ID: image.ID, Category: "personal", Name: image.Name, ImageURL: url, ThumbnailURL: url + "?thumbnail=1"}
}

func (s *Server) audioBackgroundOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !s.requireAPIAccess(w, r) {
		return "", false
	}
	if s.store == nil || s.mediaStorage() == nil {
		s.writeError(w, http.StatusServiceUnavailable, "背景圖儲存尚未就緒。")
		return "", false
	}
	owner, err := s.owner(r)
	if err != nil {
		s.storeFailure(w, err)
		return "", false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return owner, true
}

func (s *Server) apiAudioBackgrounds(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.audioBackgroundOwner(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		s.uploadAudioBackground(w, r, owner)
		return
	}
	rows, err := s.store.ListAudioBackgrounds(r.Context(), owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	personal := make([]audioBackground, 0, len(rows))
	for _, row := range rows {
		personal = append(personal, personalBackground(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": audioPresets, "personal": personal, "default_id": defaultAudioPreset})
}

func (s *Server) uploadAudioBackground(w http.ResponseWriter, r *http.Request, owner string) {
	decision, allowed := s.admitRequest(w, r, "upload", owner)
	if !allowed {
		return
	}
	defer decision.Release()
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAudioBackgroundBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		s.writeError(w, http.StatusRequestEntityTooLarge, "背景圖上限為 8 MiB。")
		return
	}
	if err != nil || len(data) == 0 {
		s.writeError(w, http.StatusBadRequest, "無法讀取背景圖，請重新選擇。")
		return
	}
	var extension string
	switch http.DetectContentType(data) {
	case "image/jpeg":
		extension = ".jpg"
	case "image/png":
		extension = ".png"
	case "image/webp":
		extension = ".webp"
	default:
		s.writeError(w, http.StatusUnsupportedMediaType, "請選擇 JPEG、PNG 或 WebP 圖片。")
		return
	}
	dir, cleanup, err := s.jobTempDir("vidora-audio-background-")
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	defer cleanup()
	source := filepath.Join(dir, "source"+extension)
	imagePath, thumbPath := filepath.Join(dir, "image.jpg"), filepath.Join(dir, "thumb.jpg")
	if err := os.WriteFile(source, data, 0o600); err != nil {
		s.storeFailure(w, err)
		return
	}
	if err := media.PrepareBackgroundImage(r.Context(), source, imagePath, thumbPath); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			s.writeError(w, http.StatusServiceUnavailable, "讀取背景圖需要 FFmpeg 與 FFprobe。")
		} else {
			s.writeError(w, http.StatusUnsupportedMediaType, "無法讀取圖片，請確認檔案完整且不超過 2400 萬像素。")
		}
		return
	}

	image := store.AudioBackgroundImage{
		ID:   rand.Text(),
		Name: safeBasename(r.URL.Query().Get("filename"), "自訂背景圖"),
	}
	storage := s.mediaStorage()
	image.ImageKey, err = storage.Save("audio-backgrounds/"+image.ID+"/image.jpg", imagePath, "image/jpeg")
	if err == nil {
		image.ThumbnailKey, err = storage.Save("audio-backgrounds/"+image.ID+"/thumb.jpg", thumbPath, "image/jpeg")
	}
	if err == nil {
		err = s.store.SaveAudioBackground(r.Context(), owner, image)
	}
	if err != nil {
		for _, key := range []string{image.ImageKey, image.ThumbnailKey} {
			if key != "" {
				_ = storage.Delete(key)
			}
		}
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"background": personalBackground(image)})
}

func (s *Server) apiAudioBackgroundImage(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.audioBackgroundOwner(w, r)
	if !ok {
		return
	}
	image, err := s.store.AudioBackground(r.Context(), owner, r.PathValue("id"))
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if image == nil {
		s.notFound(w, r)
		return
	}
	key := image.ImageKey
	if r.URL.Query().Get("thumbnail") == "1" {
		key = image.ThumbnailKey
	}
	media.ServeObject(w, r, s.mediaStorage(), media.ServeOptions{
		Key: key, MimeType: "image/jpeg", CacheControl: "private, no-store", ErrorWriter: s.writeError,
	})
}

func (s *Server) apiSetAudioBackground(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.audioBackgroundOwner(w, r)
	if !ok {
		return
	}
	body, ok := readJSONObject(w, r, 4096, true)
	if !ok {
		return
	}
	id, ok := body["id"].(string)
	if !ok || len(id) > 80 {
		s.writeError(w, http.StatusBadRequest, "請選擇有效的背景圖。")
		return
	}
	_, preset := presetBackground(id)
	videoID := r.PathValue("videoId")
	if err := s.store.SetAudioBackground(r.Context(), owner, videoID, id, id != "" && !preset); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
		} else {
			s.storeFailure(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"background": audioBackgroundFor(id, "")})
}

func audioBackgroundFor(id, sharePrefix string) audioBackground {
	if id == "" {
		id = defaultAudioPreset
	}
	if preset, ok := presetBackground(id); ok {
		return preset
	}
	if sharePrefix != "" {
		return audioBackground{Category: "personal", ImageURL: sharePrefix + "background"}
	}
	return personalBackground(store.AudioBackgroundImage{ID: id})
}

func (s *Server) shareAudioBackground(w http.ResponseWriter, r *http.Request, token, videoID string) error {
	access, err := s.sharedAccess(r, token, videoID)
	if err != nil {
		return err
	}
	if access.Share.FolderID != nil && videoID == "" {
		return share.NewError(http.StatusNotFound, messageSharePickVideo)
	}
	video, err := s.sharePlaybackVideo(r.Context(), access.Share)
	if err != nil {
		return err
	}
	id := textOf(video["audio_background"])
	if _, preset := presetBackground(id); textOf(video["media_kind"]) != "audio" || id == "" || preset {
		return share.NewError(http.StatusNotFound, "找不到自訂背景圖。")
	}
	if s.mediaStorage() == nil {
		return errShareUnavailable
	}
	image, err := s.store.AudioBackground(r.Context(), access.Share.Owner, id)
	if err != nil {
		return err
	}
	if image == nil {
		return share.NewError(http.StatusNotFound, "找不到自訂背景圖。")
	}
	session := cookieValue(r, share.ViewCookie)
	media.ServeObject(w, r, s.mediaStorage(), media.ServeOptions{
		Key: image.ImageKey, MimeType: "image/jpeg", CacheControl: "no-store", ErrorWriter: shareStreamError,
		Allowed: func() bool {
			current, err := s.shareAccess(context.Background(), token, videoID, session)
			if err != nil {
				return false
			}
			video, err := s.sharePlaybackVideo(context.Background(), current.Share)
			return err == nil && textOf(video["media_kind"]) == "audio" && textOf(video["audio_background"]) == id
		},
	})
	return nil
}

func audioMediaTypeForShare(mediaType, key string) bool {
	known := media.AudioContentType(key)
	return known != "" && strings.EqualFold(mediaType, known)
}
