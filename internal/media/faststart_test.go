package media

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mp4Box builds one top-level box with a 32-bit size.
func mp4Box(boxType string, payload []byte) []byte {
	box := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
	copy(box[4:8], boxType)
	copy(box[8:], payload)
	return box
}

// mp4LargeBox builds one box with a 64-bit largesize header.
func mp4LargeBox(boxType string, payload []byte) []byte {
	box := make([]byte, 16+len(payload))
	binary.BigEndian.PutUint32(box[:4], 1)
	copy(box[4:8], boxType)
	binary.BigEndian.PutUint64(box[8:16], uint64(len(box)))
	copy(box[16:], payload)
	return box
}

func joinBytes(parts ...[]byte) []byte {
	var out []byte
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func TestIsFaststart(t *testing.T) {
	ftyp := mp4Box("ftyp", []byte("isom0000"))
	moov := mp4Box("moov", []byte("meta"))
	mdat := mp4Box("mdat", []byte("0123456789"))
	cases := []struct {
		name    string
		content []byte
		want    bool
		wantErr bool
	}{
		{name: "moov before mdat", content: joinBytes(ftyp, moov, mdat), want: true},
		{name: "mdat before moov", content: joinBytes(ftyp, mdat, moov), want: false},
		{name: "free box between", content: joinBytes(ftyp, mp4Box("free", []byte("xx")), moov, mdat), want: true},
		{name: "largesize mdat first", content: joinBytes(ftyp, mp4LargeBox("mdat", []byte("0123")), moov), want: false},
		{name: "largesize moov first", content: joinBytes(ftyp, mp4LargeBox("moov", []byte("xx")), mdat), want: true},
		{name: "mdat and nothing else", content: joinBytes(ftyp, mdat), want: false},
		{name: "no moov at all", content: joinBytes(ftyp, mp4Box("free", []byte("xx"))), wantErr: true},
		{name: "truncated header", content: []byte("fty"), wantErr: true},
		{name: "invalid box size", content: joinBytes([]byte{0, 0, 0, 4, 'f', 'r', 'e', 'e'}), wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "clip.mp4")
			if err := os.WriteFile(path, tc.content, 0o644); err != nil {
				t.Fatalf("write: %v", err)
			}
			got, err := IsFaststart(path)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("IsFaststart = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("IsFaststart: %v", err)
			}
			if got != tc.want {
				t.Fatalf("IsFaststart = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRearrangeFaststartKeepsEveryStreamOfAnExtensionlessUpload pins the
// two upload-shaped hazards: the input is an extensionless temporary
// (vidora-upload-*), so the output must still be a real MP4, and a
// multi-track original must keep every stream through the remux (no
// silent -map-less stream selection).
func TestRearrangeFaststartKeepsEveryStreamOfAnExtensionlessUpload(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is not installed")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.mp4")
	command := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=1:size=128x128:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=880:duration=1",
		"-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", source)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create sample: %v: %s", err, output)
	}
	// The upload pipeline hands over an extensionless temporary.
	upload, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read sample: %v", err)
	}
	path := filepath.Join(dir, "vidora-upload-123456")
	if err := os.WriteFile(path, upload, 0o644); err != nil {
		t.Fatalf("write upload temp: %v", err)
	}
	if faststart, err := IsFaststart(path); err != nil || faststart {
		t.Fatalf("sample faststart = %v, %v; want a non-faststart input", faststart, err)
	}
	rearranged, err := RearrangeFaststart(context.Background(), ffmpeg, path)
	if err != nil {
		t.Fatalf("rearrange extensionless input: %v", err)
	}
	if filepath.Ext(rearranged) != ".mp4" {
		t.Fatalf("rearranged path = %q, want an .mp4 output", rearranged)
	}
	if faststart, err := IsFaststart(rearranged); err != nil || !faststart {
		t.Fatalf("rearranged faststart = %v, %v; want faststart", faststart, err)
	}
	probe := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=codec_type",
		"-of", "csv=p=0", rearranged)
	output, err := probe.CombinedOutput()
	if err != nil {
		t.Fatalf("probe rearranged: %v: %s", err, output)
	}
	counts := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		counts[strings.TrimSpace(line)]++
	}
	if counts["video"] != 1 || counts["audio"] != 2 {
		t.Fatalf("rearranged streams = %q, want 1 video + 2 audio (all tracks kept)", output)
	}
}

// TestRearrangeFaststartWithRealFFmpeg exercises the real tool when it is
// installed: a default ffmpeg MP4 parks moov at the tail, and the remux
// must move it to the front without touching the streams.
func TestRearrangeFaststartWithRealFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	path := filepath.Join(t.TempDir(), "clip.mp4")
	command := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=1:size=128x128:rate=10",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create sample: %v: %s", err, output)
	}
	faststart, err := IsFaststart(path)
	if err != nil {
		t.Fatalf("check sample: %v", err)
	}
	if faststart {
		t.Skip("this ffmpeg already writes faststart MP4s by default")
	}
	rearranged, err := RearrangeFaststart(context.Background(), ffmpeg, path)
	if err != nil {
		t.Fatalf("rearrange: %v", err)
	}
	faststart, err = IsFaststart(rearranged)
	if err != nil {
		t.Fatalf("check rearranged: %v", err)
	}
	if !faststart {
		t.Fatal("the rearranged file is still not faststart")
	}
}
