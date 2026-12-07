package readingvoice

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

// ErrInvalidMP3 is a definitive decode failure. A missing or timed-out
// validator is a local interruption and may be retried from staging.
var ErrInvalidMP3 = errors.New("MP3 contains invalid audio")

// ValidateSavedMP3 decodes bounded provider data before Vidora retires a
// previously playable version. A frame sync word or ID3 header alone is not
// enough to treat a part as playable.
func ValidateSavedMP3(parent context.Context, audio []byte) error {
	if len(audio) > MaxAudioBytes || !isMP3(audio) {
		return ErrInvalidMP3
	}
	binary, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	decode := exec.CommandContext(ctx, binary, "-nostdin", "-hide_banner", "-loglevel", "error", "-xerror",
		"-abort_on", "empty_output", "-f", "mp3", "-i", "pipe:0", "-map", "0:a:0", "-f", "null", "-")
	decode.Stdin, decode.Stdout, decode.Stderr = bytes.NewReader(audio), io.Discard, io.Discard
	err = decode.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && exitError.ExitCode() > 0 {
		return ErrInvalidMP3
	}
	return err
}
