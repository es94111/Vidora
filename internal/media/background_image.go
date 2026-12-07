package media

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"
)

const MaxBackgroundPixels = 24_000_000

var ErrInvalidBackgroundImage = errors.New("invalid background image")

// PrepareBackgroundImage renders two single-frame JPEGs. Re-encoding strips
// camera metadata and gives every client the same type to decode.
func PrepareBackgroundImage(ctx context.Context, input, imagePath, thumbnailPath string) error {
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		return err
	}
	binary, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, probe, "-v", "error", "-protocol_whitelist", "file",
		"-select_streams", "v:0", "-show_entries", "stream=width,height", "-of", "json", input).Output()
	if err != nil {
		return ErrInvalidBackgroundImage
	}
	var metadata struct {
		Streams []struct {
			Width  int64
			Height int64
		}
	}
	if err := json.Unmarshal(data, &metadata); err != nil || len(metadata.Streams) != 1 {
		return ErrInvalidBackgroundImage
	}
	size := metadata.Streams[0]
	if size.Width <= 0 || size.Height <= 0 || size.Width > MaxBackgroundPixels/size.Height {
		return ErrInvalidBackgroundImage
	}

	args := []string{"-v", "error", "-xerror", "-nostdin", "-protocol_whitelist", "file,pipe",
		"-threads", "1", "-i", input}
	for _, output := range []struct{ dimensions, path string }{
		{"1600:1600", imagePath}, {"320:320", thumbnailPath},
	} {
		args = append(args, "-map", "0:v:0", "-frames:v", "1", "-map_metadata", "-1",
			"-vf", "scale="+output.dimensions+":force_original_aspect_ratio=decrease",
			"-c:v", "mjpeg", "-q:v", "3", "-threads", "1", "-update", "1", output.path)
	}
	if err := exec.CommandContext(ctx, binary, args...).Run(); err != nil {
		return ErrInvalidBackgroundImage
	}
	return nil
}
