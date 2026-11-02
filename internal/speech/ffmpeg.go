package speech

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// SilenceFilter is the ffmpeg silencedetect argument speech spans are cut from.
const SilenceFilter = "silencedetect=noise=-36dB:d=0.45"

// DurationSeconds reports the recording length, falling back to the duration
// already known when ffprobe is absent or cannot read the file.
func DurationSeconds(ctx context.Context, path string, fallbackMS int64) float64 {
	ffprobe, err := exec.LookPath("ffprobe")
	if err == nil {
		command := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1", path)
		if output, err := command.Output(); err == nil {
			if value, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64); err == nil {
				return max(0, value)
			}
		}
	}
	fallback := float64(fallbackMS) / 1000
	if fallback < 1 {
		return 1
	}
	return fallback
}

// ProbeDurationMS reports the recording length in milliseconds. The second
// result is false when ffprobe is missing or the file cannot be read, which is
// what makes a URL import refuse without the tool.
func ProbeDurationMS(ctx context.Context, path string) (int64, bool) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, false
	}
	command := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1", path)
	output, err := command.Output()
	if err != nil {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil {
		return 0, false
	}
	return int64(value * 1000), true
}

// SpeechRanges reports the clips to transcribe for a recording. Silence is
// detected with ffmpeg, cut out, and the remaining speech is grouped into
// provider requests.
func SpeechRanges(ctx context.Context, path string, duration float64, getenv func(string) string) ([]Range, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, ErrMissingFFmpeg
	}
	timeout := max(120, int(duration*4))
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, ffmpeg, "-hide_banner", "-nostats", "-i", path,
		"-vn", "-af", SilenceFilter, "-f", "null", "-")
	output, runErr := command.CombinedOutput()
	log := string(output)
	ranges, err := SilenceRanges(log, duration)
	if err != nil {
		return nil, err
	}
	if runErr != nil && len(ranges) == 0 {
		return nil, fmt.Errorf("FFmpeg 無法讀取影片音訊。%s", truncateRunes(strings.TrimSpace(tailOf(log, 700)), 700))
	}
	return ClipRanges(SpeechSpans(ranges, duration), float64(ClipSeconds(getenv))), nil
}

// ExtractClip cuts one speech range out of the recording. The seek stays on the
// input side so the container index is used instead of decoding and discarding
// the whole recording again for every clip.
func ExtractClip(ctx context.Context, videoPath, audioPath string, start, end float64) error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ErrMissingFFmpeg
	}
	runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-ss", fmt.Sprintf("%.3f", start), "-i", videoPath,
		"-t", fmt.Sprintf("%.3f", end-start),
		"-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", audioPath)
	output, runErr := command.CombinedOutput()
	if runErr != nil {
		return fmt.Errorf("FFmpeg 音訊切片失敗：%s", tailOf(string(output), 500))
	}
	return nil
}

// HasFFmpeg reports whether the audio tool is on PATH.
func HasFFmpeg() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// HasFFprobe reports whether the duration probe is on PATH.
func HasFFprobe() bool {
	_, err := exec.LookPath("ffprobe")
	return err == nil
}

func tailOf(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}
