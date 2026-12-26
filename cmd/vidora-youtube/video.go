// Command vidora-youtube downloads a single public YouTube video on the user's desktop.
package main

import (
	"context"

	"github.com/es94111/vidora/internal/downloader"
)

func videoURL(raw string) string { return downloader.PublicYouTubeURL(raw) }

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
