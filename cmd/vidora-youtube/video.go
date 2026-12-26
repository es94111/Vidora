// Command vidora-youtube downloads a single public YouTube video on the user's desktop.
package main

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/downloader"
)

var videoID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

// Rebuild from an ID. Never forward credentials, playlist parameters, tracking
// data, an arbitrary host, or an extractor option from the browser.
func videoURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	var id string
	switch strings.ToLower(u.Host) {
	case "youtu.be":
		id = strings.TrimPrefix(u.Path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "www.youtube-nocookie.com", "youtube-nocookie.com":
		if u.Path == "/watch" {
			id = u.Query().Get("v")
		} else {
			kind, value, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
			if kind == "shorts" || kind == "live" || kind == "embed" {
				id = value
			}
		}
	}
	if !videoID.MatchString(id) {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + id
}

type extractor interface {
	SourceResolutions(context.Context, string) ([]int, error)
	DownloadAtShortEdge(context.Context, string, string, int64, int64, int) (*downloader.Result, error)
	DownloadAtResolution(context.Context, string, string, int64, int64, downloader.DownloadResolution) (*downloader.Result, error)
}

func download(ctx context.Context, f extractor, target, dir string, edge int, limit int64) (*downloader.Result, error) {
	if edge == 0 {
		return f.DownloadAtResolution(ctx, target, dir, limit, 0, downloader.HighestResolution)
	}
	return f.DownloadAtShortEdge(ctx, target, dir, limit, 0, edge)
}
