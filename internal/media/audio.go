package media

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const AudioPlaybackMimeType = "audio/mp4"

func AudioContentType(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".wav":
		return "audio/wav"
	default:
		return ""
	}
}

func PlaybackTypeForSource(key string) string {
	if AudioContentType(key) != "" {
		return AudioPlaybackMimeType
	}
	return PlaybackMimeType
}

type AudioInfo struct {
	DurationMS int64
	// Direct reports a file that players can jump in exactly. An MP3 has no index of its
	// times, so they estimate, and with a variable bit rate they land up to 13 seconds
	// away from the line that was clicked. It gets an AAC copy like any other format.
	Direct bool
}

// ValidateAudio verifies the container and decodes its audio track
// before the upload can replace the stored source.
func ValidateAudio(ctx context.Context, path, filename string) (AudioInfo, error) {
	output, err := probePlaybackSource(ctx, path)
	if err != nil {
		return AudioInfo{}, err
	}
	var report probeReport
	if err := json.Unmarshal(output, &report); err != nil {
		return AudioInfo{}, err
	}
	duration, err := strconv.ParseFloat(report.Format.Duration, 64)
	if err != nil || math.IsNaN(duration) || duration < .001 || duration >= float64(math.MaxInt64)/1000 {
		return AudioInfo{}, errors.New("invalid audio duration")
	}

	var audioCodec string
	for _, stream := range report.Streams {
		if stream.CodecType == "video" && stream.Disposition.AttachedPic == 0 {
			return AudioInfo{}, errors.New("unexpected video track")
		}
		if stream.CodecType == "audio" && audioCodec == "" {
			audioCodec = stream.CodecName
		}
	}
	if audioCodec == "" {
		return AudioInfo{}, errors.New("missing audio track")
	}
	formats := strings.Split(report.Format.FormatName, ",")
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	if !slices.Contains(formats, format) {
		return AudioInfo{}, errors.New("audio container does not match extension")
	}

	// Bound wall time for the full decode, independently of the recording length.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-xerror", "-nostdin",
		"-protocol_whitelist", "file,pipe", "-i", path, "-map", "0:a:0", "-abort_on", "empty_output",
		"-f", "null", "-")
	if err := command.Run(); err != nil {
		return AudioInfo{}, err
	}
	return AudioInfo{
		DurationMS: int64(math.Round(duration * 1000)),
		Direct:     format == "m4a" && audioCodec == "aac" && !strings.EqualFold(strings.TrimSpace(report.Format.Tags.MajorBrand), "qt"),
	}, nil
}
