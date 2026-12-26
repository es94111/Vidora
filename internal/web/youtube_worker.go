package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/downloader"
)

// Never take the worker host or credentials from a URL, forward browser
// headers, use HTTP_PROXY or follow redirects. The desktop tool stays private.
var clusterTransport = &http.Transport{DisableCompression: true, IdleConnTimeout: 30 * time.Second}
var (
	errWorkerUnavailable = errors.New("影片下載服務暫時無法連線，請稍後重試。")
	errWorkerBusy        = errors.New("影片下載服務忙碌中，請稍後重試。")
	errWorkerResponse    = errors.New("下載服務回傳的影片資料不完整，請重試。")
)

func (s *Server) workerTarget(raw string) string {
	if s.environment["VIDORA_YOUTUBE_WORKER"] != "1" {
		return ""
	}
	return downloader.PublicYouTubeURL(raw)
}

func (s *Server) workerRequest(ctx context.Context, action, canonical string, edge int, limit int64, quality downloader.DownloadResolution) (*http.Response, error) {
	payload, err := json.Marshal(map[string]any{"url": canonical, "edge": edge, "limit": limit, "resolution": quality})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://vidora-youtube:17644/v1/"+action, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	transport := s.youtubeTransport
	if transport == nil {
		transport = clusterTransport
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errWorkerUnavailable
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusConflict:
		return nil, errWorkerBusy
	case http.StatusRequestEntityTooLarge:
		return nil, &downloader.SizeLimitError{}
	case http.StatusUnprocessableEntity:
		if resp.Header.Get("X-Vidora-Error") == "verification" {
			return nil, downloader.ErrYouTubeVerification
		}
		return nil, errors.New("無法下載，請確認影片已公開且所選畫質仍可用。")
	}
	return nil, errWorkerUnavailable
}

func (s *Server) workerResolutions(ctx context.Context, target string) ([]int, error) {
	resp, err := s.workerRequest(ctx, "resolutions", target, 0, 0, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data struct{ Resolutions []int }
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &data) != nil || data.Resolutions == nil {
		return nil, errWorkerResponse
	}
	for _, edge := range data.Resolutions {
		if edge < 1 || edge > 16384 {
			return nil, errWorkerResponse
		}
	}
	return data.Resolutions, nil
}

// Stream to the job's private temporary directory. The pipeline probes the
// result and checks dimensions before publishing it to the owner's library.
func (s *Server) workerDownload(ctx context.Context, target, dir string, limit int64, edge int, quality downloader.DownloadResolution) (*downloader.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 46*time.Minute)
	defer cancel()
	resp, err := s.workerRequest(ctx, "download", target, edge, limit, quality)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > limit {
		return nil, &downloader.SizeLimitError{}
	}
	name, err := url.PathUnescape(resp.Header.Get("X-Vidora-Filename"))
	ext := filepath.Ext(name)
	types := map[string]string{".mp4": "video/mp4", ".webm": "video/webm", ".mkv": "video/x-matroska", ".mov": "video/quicktime"}
	if err != nil || resp.ContentLength <= 0 || types[ext] == "" || types[ext] != resp.Header.Get("Content-Type") || strings.ContainsAny(name, "/\\\r\n\x00") {
		return nil, errWorkerResponse
	}
	file, err := os.CreateTemp(dir, "source-*"+ext)
	if err != nil {
		return nil, err
	}
	n, copyErr := io.Copy(file, io.LimitReader(resp.Body, resp.ContentLength+1))
	closeErr := file.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if copyErr != nil || closeErr != nil || n != resp.ContentLength {
		return nil, errWorkerResponse
	}
	return &downloader.Result{Title: strings.TrimSuffix(name, ext), Path: file.Name()}, nil
}
