package downloader

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Result is one imported video file.
type Result struct {
	Title      string
	DurationMS int64
	Path       string
}

// DownloadResolution is the requested source quality. An empty value preserves
// the format preference of older clients and background jobs.
type DownloadResolution string

const (
	HighestResolution            DownloadResolution = "highest"
	ResolutionUnavailableMessage                    = "來源沒有符合所選解析度上限的影片版本，請提高上限或選擇最高解析度。"
)

func (r DownloadResolution) Valid() bool {
	switch r {
	case HighestResolution, "2160p", "1440p", "1080p", "720p", "480p", "360p":
		return true
	}
	return false
}

// MaxShortEdge is zero for an uncapped resolution.
func (r DownloadResolution) MaxShortEdge() int {
	pixels, _ := strconv.Atoi(strings.TrimSuffix(string(r), "p"))
	return pixels
}

func (r DownloadResolution) Exceeds(width, height int) bool {
	limit := r.MaxShortEdge()
	return limit > 0 && width > limit && height > limit
}

// Download fetches one video into outputDir and returns what it stored.
//
// The limits are applied twice on purpose: the metadata pass refuses a video
// whose size or duration is already known, before any bytes move, and the
// download itself caps the file so a manifest that understates its size cannot
// fill the disk. The same two passes are what the Python hook and max_filesize
// option did.
func (fetcher *Fetcher) Download(ctx context.Context, raw, outputDir string, maxBytes, maxDurationMS int64) (*Result, error) {
	return fetcher.DownloadAtResolution(ctx, raw, outputDir, maxBytes, maxDurationMS, "")
}

// DownloadAtResolution applies the same format preference to the metadata
// and transfer passes so the size limit refers to the chosen format.
func (fetcher *Fetcher) DownloadAtResolution(ctx context.Context, raw, outputDir string, maxBytes, maxDurationMS int64, resolution DownloadResolution) (*Result, error) {
	if resolution != "" && !resolution.Valid() {
		return nil, &ValidationError{Message: "下載解析度不正確。"}
	}
	return fetcher.download(ctx, raw, outputDir, maxBytes, maxDurationMS, resolution, 0)
}

// DownloadAtShortEdge downloads a source format with the requested short edge.
func (fetcher *Fetcher) DownloadAtShortEdge(ctx context.Context, raw, outputDir string, maxBytes, maxDurationMS int64, shortEdge int) (*Result, error) {
	if shortEdge <= 0 {
		return nil, &ValidationError{Message: "下載解析度不正確。"}
	}
	return fetcher.download(ctx, raw, outputDir, maxBytes, maxDurationMS, HighestResolution, shortEdge)
}

func (fetcher *Fetcher) download(ctx context.Context, raw, outputDir string, maxBytes, maxDurationMS int64, resolution DownloadResolution, shortEdge int) (*Result, error) {
	target, err := fetcher.guard().Follow(ctx, raw)
	if err != nil {
		return nil, err
	}
	directory, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, &ValidationError{Message: unreachableMessage}
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return nil, &ValidationError{Message: unreachableMessage}
	}

	options := downloadFormatOptions(resolution)
	if shortEdge > 0 {
		before, err := fetcher.inspectMetadata(ctx, target, options)
		if err != nil {
			if formatUnavailable(err) {
				return nil, &ValidationError{Message: ExactResolutionUnavailableMessage}
			}
			return nil, err
		}
		return fetcher.downloadExactResolution(ctx, target, directory, maxBytes, maxDurationMS, shortEdge, before, options)
	}
	before, err := fetcher.inspect(ctx, target, options)
	if err != nil {
		return nil, err
	}
	if resolution != "" {
		if result, handled, err := fetcher.downloadQualityVariants(ctx, target, directory, maxBytes, maxDurationMS, resolution, before, options); handled {
			return result, err
		}
		width, height := formatDimensions(selectedVideo(before))
		if resolution.Exceeds(width, height) {
			return nil, &ValidationError{Message: ResolutionUnavailableMessage}
		}
	}
	return fetcher.downloadFormat(ctx, target, directory, maxBytes, maxDurationMS, before, options)
}

func (fetcher *Fetcher) downloadFormat(ctx context.Context, target, directory string, maxBytes, maxDurationMS int64, before map[string]any, options []string) (*Result, error) {
	if err := fetcher.check(ctx); err != nil {
		return nil, err
	}
	if reason := LimitFilter(maxBytes, maxDurationMS)(before); reason != "" {
		return nil, limitError(reason)
	}

	if err := fetcher.fetch(ctx, target, directory, maxBytes, options); err != nil {
		return nil, fetcher.describe(err)
	}

	path, size, err := largestVideo(directory)
	if err != nil {
		return nil, err
	}
	if maxBytes != 0 && size > maxBytes {
		return nil, &SizeLimitError{}
	}

	durationMS := int64(0)
	if duration, ok := durationMilliseconds(before["duration"]); ok {
		durationMS = duration
	}
	if maxDurationMS != 0 && durationMS > maxDurationMS {
		return nil, &DurationLimitError{}
	}

	title := truncateRunes(cleanText(before["title"]), maxPlaylistTitle)
	if title == "" {
		title = "網路影片"
	}
	return &Result{Title: title, DurationMS: durationMS, Path: path}, nil
}

// formatOptions choose the stored file. H.264 video up to 1080p with AAC audio
// is preferred and merged into an MP4, which browsers and iPhone play as it is
// without a WebM copy. A site without such streams still yields its best
// format, merged into MKV when MP4 cannot hold it, and keeps the WebM path.
//
// The metadata pass uses the same options, so the size it reports and the
// limits applied to it describe the file the download will actually fetch.
var formatOptions = []string{
	"--format", "bv*+ba/b",
	"--format-sort", "vcodec:h264,res:1080,acodec:aac",
	"--merge-output-format", "mp4/mkv",
}

func downloadFormatOptions(resolution DownloadResolution) []string {
	if resolution == "" {
		return formatOptions
	}
	sort := "res"
	if limit := resolution.MaxShortEdge(); limit > 0 {
		sort += ":" + strconv.Itoa(limit)
	}
	return []string{
		"--format", "bv*+ba/bv*",
		"--format-sort-force", "--format-sort", sort + ",vcodec:h264,acodec:aac",
		"--merge-output-format", "mp4/mkv",
	}
}

// inspect reads the metadata without media so the limits can be applied first.
func (fetcher *Fetcher) inspect(ctx context.Context, target string, formats []string) (map[string]any, error) {
	info, err := fetcher.inspectMetadata(ctx, target, formats)
	if err != nil && !errors.Is(err, ErrMissingYtDlp) {
		return nil, ErrNothingDownloaded
	}
	return info, err
}

func (fetcher *Fetcher) inspectMetadata(ctx context.Context, target string, formats []string) (map[string]any, error) {
	options := append([]string{"--no-playlist", "--skip-download", "--dump-single-json"}, formats...)
	output, err := fetcher.run(ctx, target, options...)
	if err != nil {
		return nil, fetcher.describe(err)
	}
	info, decodeErr := metadata(output)
	if decodeErr != nil || len(info) == 0 {
		return nil, ErrNothingDownloaded
	}
	return info, nil
}

// fetch performs the download itself, capped at maxBytes.
func (fetcher *Fetcher) fetch(ctx context.Context, target, directory string, maxBytes int64, formats []string) error {
	options := append([]string{"--no-playlist"}, formats...)
	options = append(options, "--output", filepath.Join(directory, "%(id)s.%(ext)s"))
	if maxBytes > 0 {
		options = append(options, "--max-filesize", strconv.FormatInt(maxBytes, 10))
	}
	_, err := fetcher.run(ctx, target, options...)
	return err
}

// describe turns an extractor failure into the message the importer reports.
func (fetcher *Fetcher) describe(err error) error {
	var extractor *extractorError
	if errors.As(err, &extractor) {
		switch {
		case extractor.mentions("max-filesize", "maximum file size", "file is larger"):
			return &SizeLimitError{}
		case extractor.mentions(SizeLimitMessage):
			return &SizeLimitError{}
		case extractor.mentions(DurationLimitMessage):
			return &DurationLimitError{}
		}
	}
	return err
}

// largestVideo picks the biggest file the download left behind.
func largestVideo(directory string) (string, int64, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", 0, ErrNoPlayableFile
	}
	path, size := "", int64(-1)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if !VideoExtensions[strings.ToLower(filepath.Ext(entry.Name()))] {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		if info.Size() > size {
			path, size = filepath.Join(directory, entry.Name()), info.Size()
		}
	}
	if path == "" {
		return "", 0, ErrNoPlayableFile
	}
	return path, size, nil
}

// limitError returns the typed error for a match-filter message.
func limitError(reason string) error {
	if reason == DurationLimitMessage {
		return &DurationLimitError{}
	}
	return &SizeLimitError{}
}
