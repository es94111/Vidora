package main

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/downloader"
)

// This is a short-lived, loopback-only companion. The browser sends no
// credentials. Only a configured origin can start a single public download.
func newBridge(origin string, f extractor) http.Handler {
	handle := videoHandler(f, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address || r.Header.Get("Origin") != origin || !validOrigin(origin) {
			http.Error(w, "拒絕連線", 403)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Vary", "Origin")
		if r.URL.Path != "/v1/resolutions" && r.URL.Path != "/v1/download" {
			http.NotFound(w, r)
			return
		}
		if r.Method == "OPTIONS" {
			h.Set("Access-Control-Allow-Methods", "POST")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			h.Set("Access-Control-Allow-Private-Network", "true")
			w.WriteHeader(204)
			return
		}
		handle.ServeHTTP(w, r)
	})
}

func videoHandler(f extractor, parallel int) http.Handler {
	busy := make(chan struct{}, parallel)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/resolutions" && r.URL.Path != "/v1/download" {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "要求格式錯誤", 400)
			return
		}
		var input struct {
			URL        string
			Edge       int
			Limit      int64
			Resolution downloader.DownloadResolution
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Edge < 0 || input.Edge > 16384 || input.Limit < 0 || (input.Resolution != "" && (!input.Resolution.Valid() || input.Edge != 0)) {
			http.Error(w, "要求格式錯誤", 400)
			return
		}
		target := videoURL(input.URL)
		if target == "" {
			http.Error(w, "請貼上單部 YouTube 影片網址。", 400)
			return
		}
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		default:
			http.Error(w, "本機正在下載另一部影片。", 409)
			return
		}
		ctx := r.Context()
		if r.URL.Path == "/v1/resolutions" {
			edges, err := f.SourceResolutions(ctx, target)
			if err != nil {
				report(w, err)
				return
			}
			h.Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string][]int{"resolutions": edges})
			return
		}
		if input.Limit == 0 {
			input.Limit = maxBytes
		}
		dir, err := os.MkdirTemp("", "vidora-youtube-*")
		if err != nil {
			http.Error(w, "無法建立暫存檔。", 500)
			return
		}
		defer os.RemoveAll(dir)
		limit := min(input.Limit, int64(maxBytes))
		var result *downloader.Result
		if input.Resolution != "" {
			result, err = f.DownloadAtResolution(ctx, target, dir, limit, 0, input.Resolution)
		} else {
			result, err = download(ctx, f, target, dir, input.Edge, limit)
		}
		if err != nil {
			report(w, err)
			return
		}
		ext := strings.ToLower(filepath.Ext(result.Path))
		contentType := map[string]string{".mp4": "video/mp4", ".mkv": "video/x-matroska", ".webm": "video/webm", ".mov": "video/quicktime"}[ext]
		if contentType == "" {
			http.Error(w, "不支援的影片格式。", 422)
			return
		}
		file, err := os.Open(result.Path)
		if err != nil {
			http.Error(w, "無法讀取影片檔。", 500)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
			http.Error(w, "影片檔案大小不符。", 413)
			return
		}
		name := strings.Map(func(r rune) rune {
			if r < 32 || strings.ContainsRune("/\\:", r) {
				return '_'
			}
			return r
		}, result.Title)
		h.Set("Content-Type", contentType)
		h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ext}))
		h.Set("X-Vidora-Filename", url.PathEscape(name+ext))
		h.Set("Access-Control-Expose-Headers", "X-Vidora-Filename")
		_, _ = io.Copy(w, file)
	})
}

func report(w http.ResponseWriter, err error) {
	var size *downloader.SizeLimitError
	switch {
	case errors.Is(err, downloader.ErrYouTubeVerification):
		w.Header().Set("Access-Control-Expose-Headers", "X-Vidora-Error")
		w.Header().Set("X-Vidora-Error", "verification")
		http.Error(w, "YouTube 也要求這台電腦完成驗證，請改用有權使用的影片檔。", 422)
	case errors.As(err, &size):
		http.Error(w, "影片超過檔案上限，請選較低的解析度。", 413)
	default:
		http.Error(w, "無法下載這部影片，請檢查影片是否公開及所選畫質是否可用。", 422)
	}
}
