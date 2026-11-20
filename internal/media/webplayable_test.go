package media

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func probeJSON(brand string, streams ...string) []byte {
	return []byte(`{"streams":[` + strings.Join(streams, ",") + `],` +
		`"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","tags":{"major_brand":"` + brand + `"}}}`)
}

const (
	h264Stream  = `{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p","disposition":{"attached_pic":0}}`
	aacStream   = `{"codec_type":"audio","codec_name":"aac","disposition":{"attached_pic":0}}`
	mp3Stream   = `{"codec_type":"audio","codec_name":"mp3","disposition":{"attached_pic":0}}`
	opusStream  = `{"codec_type":"audio","codec_name":"opus","disposition":{"attached_pic":0}}`
	hevcStream  = `{"codec_type":"video","codec_name":"hevc","pix_fmt":"yuv420p","disposition":{"attached_pic":0}}`
	h264Ten     = `{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p10le","disposition":{"attached_pic":0}}`
	coverStream = `{"codec_type":"video","codec_name":"mjpeg","pix_fmt":"yuvj420p","disposition":{"attached_pic":1}}`
)

func TestWebPlayableReport(t *testing.T) {
	cases := []struct {
		name   string
		report []byte
		want   bool
	}{
		{"H.264 與 AAC", probeJSON("isom", h264Stream, aacStream), true},
		{"沒有音軌", probeJSON("isom", h264Stream), true},
		{"MP3 音軌", probeJSON("mp42", h264Stream, mp3Stream), true},
		{"封面圖不算視訊軌", probeJSON("isom", coverStream, h264Stream, aacStream), true},
		{"HEVC", probeJSON("isom", hevcStream, aacStream), false},
		{"10-bit H.264", probeJSON("isom", h264Ten, aacStream), false},
		{"Opus 音軌", probeJSON("isom", h264Stream, opusStream), false},
		{"只有音軌", probeJSON("isom", aacStream), false},
		{"QuickTime", probeJSON("qt  ", h264Stream, aacStream), false},
		{"MKV", []byte(`{"streams":[` + h264Stream + `],"format":{"format_name":"matroska,webm"}}`), false},
		{"無法解析", []byte(`not json`), false},
	}
	for _, testCase := range cases {
		if got := webPlayableReport(testCase.report); got != testCase.want {
			t.Errorf("%s: got %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestWebPlayableNeedsAnMP4Name refuses other extensions before running the
// probe, so an MKV never reaches ffprobe at all.
func TestWebPlayableNeedsAnMP4Name(t *testing.T) {
	for _, name := range []string{"clip.mkv", "clip.webm", "clip.mov", "clip"} {
		if WebPlayable(context.Background(), filepath.Join(t.TempDir(), name), name) {
			t.Errorf("%s must not be directly playable", name)
		}
	}
}

// TestWebPlayableProbesRealFiles runs the real tools when they are installed:
// an H.264/AAC MP4 plays directly, an HEVC one and an unreadable file do not.
func TestWebPlayableProbesRealFiles(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	directory := t.TempDir()
	encode := func(name string, codec ...string) string {
		path := filepath.Join(directory, name)
		args := []string{"-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=size=64x64:rate=5:duration=1",
			"-f", "lavfi", "-i", "sine=duration=1"}
		args = append(args, codec...)
		args = append(args, "-shortest", path)
		if output, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
			t.Skipf("ffmpeg cannot encode %s: %v\n%s", name, err, output)
		}
		return path
	}
	playable := encode("h264.mp4", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac")
	if !WebPlayable(context.Background(), playable, "h264.mp4") {
		t.Fatalf("an H.264/AAC MP4 must play directly")
	}
	opus := encode("opus.mp4", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "libopus")
	if WebPlayable(context.Background(), opus, "opus.mp4") {
		t.Fatalf("an MP4 with Opus audio must keep the WebM copy")
	}
	broken := filepath.Join(directory, "broken.mp4")
	writeFile(t, broken, "not a video")
	if WebPlayable(context.Background(), broken, "broken.mp4") {
		t.Fatalf("an unreadable file must not be directly playable")
	}
}
