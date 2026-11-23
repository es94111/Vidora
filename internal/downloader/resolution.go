package downloader

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
)

// Format IDs are extractor output, not selector expressions.
var supportedFormatID = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

const ExactResolutionUnavailableMessage = "來源已無法提供所選解析度，請重新查詢可下載的解析度。"

type resolutionVariant struct {
	id, audio string
	edge      int
	upper     int
}

func formatDimensions(format map[string]any) (int, int) {
	width, _ := intValue(format["width"])
	height, _ := intValue(format["height"])
	return width, height
}

func selectedVideo(info map[string]any) map[string]any {
	streams, _ := info["requested_formats"].([]any)
	for _, stream := range streams {
		format, _ := stream.(map[string]any)
		if format != nil && textOf(format["vcodec"]) != "none" {
			return format
		}
	}
	return info
}

func qualityVariants(info map[string]any, resolution DownloadResolution) (known, unknown []resolutionVariant, audioOnly, muxed bool) {
	formats, _ := info["formats"].([]any)
	limit := resolution.MaxShortEdge()
	if limit == 0 {
		limit = math.MaxInt
	}
	// yt-dlp emits its formats in ascending preference order.
	for i := len(formats) - 1; i >= 0; i-- {
		format, _ := formats[i].(map[string]any)
		if format == nil || format["has_drm"] == true || textOf(format["ext"]) == "mhtml" {
			continue
		}
		audio := textOf(format["acodec"])
		if textOf(format["vcodec"]) == "none" {
			audioOnly = audioOnly || audio != "" && audio != "none"
			continue
		}
		muxed = muxed || audio != "" && audio != "none"
		id := textOf(format["format_id"])
		if !supportedFormatID.MatchString(id) {
			continue
		}
		width, height := formatDimensions(format)
		if width > 0 && height > 0 {
			edge := min(width, height)
			if edge <= limit {
				known = append(known, resolutionVariant{id: id, audio: audio, edge: edge, upper: edge})
			}
			continue
		}
		upper := limit
		if dimension := max(width, height); dimension > 0 {
			upper = min(upper, dimension)
		}
		unknown = append(unknown, resolutionVariant{id: id, audio: audio, upper: upper})
	}
	sort.SliceStable(known, func(i, j int) bool { return known[i].edge > known[j].edge })
	sort.SliceStable(unknown, func(i, j int) bool { return unknown[i].upper > unknown[j].upper })
	return
}

// sourceResolutionVariants includes a directly selected video when the
// extractor reports a single file without a formats list.
func sourceResolutionVariants(info map[string]any) (variants []resolutionVariant, audioOnly, muxed bool) {
	variants, _, audioOnly, muxed = qualityVariants(info, HighestResolution)
	if formats, _ := info["formats"].([]any); len(formats) == 0 {
		selected := selectedVideo(info)
		width, height := formatDimensions(selected)
		if edge := min(width, height); edge > 0 && textOf(selected["vcodec"]) != "none" &&
			selected["has_drm"] != true && textOf(selected["ext"]) != "mhtml" {
			variants = append(variants, resolutionVariant{edge: edge})
		}
	}
	return
}

// SourceResolutions lists confirmed video short edges without downloading media.
func (fetcher *Fetcher) SourceResolutions(ctx context.Context, raw string) ([]int, error) {
	target, err := fetcher.guard().Follow(ctx, raw)
	if err != nil {
		return nil, err
	}
	info, err := fetcher.inspect(ctx, target, downloadFormatOptions(HighestResolution))
	if err != nil {
		return nil, err
	}
	variants, _, _ := sourceResolutionVariants(info)
	resolutions := make([]int, 0, len(variants))
	for _, variant := range variants {
		if len(resolutions) == 0 || resolutions[len(resolutions)-1] != variant.edge {
			resolutions = append(resolutions, variant.edge)
		}
	}
	return resolutions, nil
}

func (fetcher *Fetcher) downloadExactResolution(ctx context.Context, target, directory string, maxBytes, maxDurationMS int64,
	shortEdge int, info map[string]any, base []string) (*Result, error) {
	variants, audioOnly, muxed := sourceResolutionVariants(info)
	for _, variant := range variants {
		if variant.edge != shortEdge {
			continue
		}
		options, metadata := base, info
		if variant.id != "" {
			options = qualityFormatOptions(base, variant, audioOnly, muxed)
			var err error
			metadata, err = fetcher.inspectMetadata(ctx, target, options)
			if formatUnavailable(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		width, height := formatDimensions(selectedVideo(metadata))
		if min(width, height) != shortEdge {
			continue
		}
		candidateDir, err := os.MkdirTemp(directory, "exact-")
		if err != nil {
			return nil, err
		}
		result, err := fetcher.downloadFormat(ctx, target, candidateDir, maxBytes, maxDurationMS, metadata, options)
		if formatUnavailable(err) {
			continue
		}
		return result, err
	}
	return nil, &ValidationError{Message: ExactResolutionUnavailableMessage}
}

func formatUnavailable(err error) bool {
	var extractor *extractorError
	return errors.As(err, &extractor) && extractor.mentions("requested format is not available", "no video formats found")
}

func qualityFormatOptions(base []string, candidate resolutionVariant, audioOnly, muxed bool) []string {
	options := append([]string(nil), base...)
	selector := "bv*[format_id=" + strconv.Quote(candidate.id) + "]"
	if candidate.audio == "none" {
		switch {
		case audioOnly:
			selector += "+ba"
		case muxed:
			selector += "+b"
			options = append(options, "--video-multistreams", "--compat-options", "no-direct-merge",
				"--postprocessor-args", "Merger+ffmpeg_o:-map -1:v:0")
		}
	}
	options[1] = selector
	return options
}

// The regular yt-dlp sort handles fully described sources in one transfer. For
// incomplete listings, try potential winners and compare their actual files.
// A muxed fallback can also supply audio for a higher video-only rendition.
func (fetcher *Fetcher) downloadQualityVariants(ctx context.Context, target, directory string, maxBytes, maxDurationMS int64,
	resolution DownloadResolution, before map[string]any, base []string) (*Result, bool, error) {
	known, unknown, audioOnly, muxed := qualityVariants(before, resolution)
	selected := selectedVideo(before)
	selectedID := textOf(selected["format_id"])
	selectedWidth, selectedHeight := formatDimensions(selected)
	needsAudio := muxed && !audioOnly && textOf(selected["acodec"]) == "none" && supportedFormatID.MatchString(selectedID)
	var bestKnown int
	if len(known) > 0 {
		bestKnown = known[0].edge
	}
	probeAlternatives := len(unknown) > 0 && unknown[0].upper > bestKnown && fetcher != nil && fetcher.ProbeDimensions != nil
	chooseKnown := bestKnown > 0 && (min(selectedWidth, selectedHeight) < bestKnown || resolution.Exceeds(selectedWidth, selectedHeight))
	if !needsAudio && !probeAlternatives && !chooseKnown {
		return nil, false, nil
	}
	if !probeAlternatives {
		candidate := resolutionVariant{id: selectedID, audio: "none"}
		if chooseKnown {
			candidate = known[0]
		}
		options := qualityFormatOptions(base, candidate, audioOnly, muxed)
		meta, err := fetcher.inspect(ctx, target, options)
		if err != nil {
			return nil, true, err
		}
		width, height := formatDimensions(selectedVideo(meta))
		if resolution.Exceeds(width, height) {
			return nil, true, &ValidationError{Message: ResolutionUnavailableMessage}
		}
		result, err := fetcher.downloadFormat(ctx, target, directory, maxBytes, maxDurationMS, meta, options)
		return result, true, err
	}

	candidates := append(known, unknown...)
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].upper > candidates[j].upper })
	ctx, cancel := context.WithTimeout(ctx, ytDlpTimeout)
	defer cancel()
	var best *Result
	var bestEdge int
	var firstFailure error
	for index, candidate := range candidates {
		if candidate.upper <= bestEdge {
			break
		}
		if err := fetcher.check(ctx); err != nil {
			return nil, true, err
		}
		candidateDir, err := os.MkdirTemp(directory, "variant-"+strconv.Itoa(index)+"-")
		if err != nil {
			return nil, true, err
		}
		options := qualityFormatOptions(base, candidate, audioOnly, muxed)
		meta, err := fetcher.inspect(ctx, target, options)
		if err == nil {
			var result *Result
			result, err = fetcher.downloadFormat(ctx, target, candidateDir, maxBytes, maxDurationMS, meta, options)
			if err == nil {
				if err := fetcher.check(ctx); err != nil {
					return nil, true, err
				}
				var width, height int
				width, height, err = fetcher.ProbeDimensions(ctx, result.Path)
				edge := min(width, height)
				if err == nil && edge <= 0 {
					err = errors.New("無法確認下載影片的解析度。")
				}
				if err == nil && resolution.Exceeds(width, height) {
					err = &ValidationError{Message: ResolutionUnavailableMessage}
				}
				if err == nil && edge > bestEdge {
					if best != nil {
						_ = os.RemoveAll(filepath.Dir(best.Path))
					}
					best, bestEdge = result, edge
					continue
				}
			}
		}
		if firstFailure == nil {
			firstFailure = err
		}
		_ = os.RemoveAll(candidateDir)
	}
	if best == nil {
		if firstFailure == nil {
			firstFailure = ErrNoPlayableFile
		}
		return nil, true, firstFailure
	}
	return best, true, nil
}
