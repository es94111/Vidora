package media

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/logging"
)

// faststartTimeout bounds one lossless remux. Copying streams is I/O
// bound and fast, but a huge file on slow storage still gets room; a
// hung ffmpeg must not hold an upload open forever.
const faststartTimeout = 15 * time.Minute

// IsFaststart reports whether the MP4 at path carries its moov box before
// the first mdat box — the layout browsers need to start playing and to
// seek from the head of the file instead of fetching the tail first. Only
// top-level box headers are read, so the check costs a few kilobytes of
// I/O regardless of file size. A file whose boxes cannot be parsed at all
// reports an error; callers treat that as "leave the file alone".
func IsFaststart(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	header := make([]byte, 16)
	offset := int64(0)
	for {
		if _, err := file.ReadAt(header[:8], offset); err != nil {
			if errors.Is(err, io.EOF) {
				return false, errors.New("faststart: no moov or mdat box found")
			}
			return false, err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		boxType := string(header[4:8])
		switch boxType {
		case "moov":
			return true, nil
		case "mdat":
			return false, nil
		}
		switch {
		case size == 1:
			// 64-bit largesize follows the type.
			if _, err := file.ReadAt(header[8:16], offset+8); err != nil {
				return false, err
			}
			size = int64(binary.BigEndian.Uint64(header[8:16]))
			if size < 16 {
				return false, fmt.Errorf("faststart: invalid largesize %d for box %q", size, boxType)
			}
		case size == 0:
			// The box runs to end of file; nothing after it can be moov.
			return false, errors.New("faststart: no moov box before end of file")
		case size < 8:
			return false, fmt.Errorf("faststart: invalid size %d for box %q", size, boxType)
		}
		offset += size
	}
}

// RearrangeFaststart rewrites the MP4 at path with its moov box moved to
// the front, copying every stream untouched (ffmpeg -map 0 -c copy), and
// returns the path of the rewritten file next to the original. The
// original is left in place; the caller decides which file to keep. Any
// failure removes the partial output and reports the error, so a failed
// remux can never replace a good original.
//
// Two details keep the remux honest for real upload files:
//   - Upload temporaries are extensionless (vidora-upload-*), so the
//     output always carries an explicit .mp4 suffix and -f mp4: ffmpeg
//     guesses the output format from the extension, and ".faststart"
//     alone would leave it nothing to guess.
//   - -map 0 copies all streams. Without it ffmpeg's automatic selection
//     keeps one stream per type and would silently drop alternate audio
//     tracks from the stored original; a stream that cannot be copied
//     into MP4 fails the remux instead, and the caller keeps the
//     original bytes.
func RearrangeFaststart(ctx context.Context, ffmpegPath, path string) (string, error) {
	extension := filepath.Ext(path)
	output := strings.TrimSuffix(path, extension) + ".faststart.mp4"
	ctx, cancel := context.WithTimeout(ctx, faststartTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, ffmpegPath,
		"-hide_banner", "-nostdin", "-loglevel", "error", "-y",
		"-protocol_whitelist", "file", "-i", path, "-map", "0", "-c", "copy", "-movflags", "+faststart",
		"-f", "mp4", output)
	result := logging.NewTailBuffer(logging.MaxCaptureBytes)
	command.Stdout, command.Stderr = result, result
	if err := command.Run(); err != nil {
		os.Remove(output)
		return "", fmt.Errorf("faststart remux: %w: %s", err, result.Tail(logging.MaxTailRunes))
	}
	return output, nil
}
