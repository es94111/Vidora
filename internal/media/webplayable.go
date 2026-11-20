package media

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// webPlayableProbeTimeout bounds one container probe. ffprobe only reads the
// header, so a slow answer means a broken file rather than a large one.
const webPlayableProbeTimeout = time.Minute

// WebPlayable reports whether an uploaded or imported file plays as it is in
// browsers and on iPhone: an MP4 holding 8-bit 4:2:0 H.264 video with AAC or
// MP3 audio, or no audio at all. Such a file needs no MP4 playback copy.
//
// Anything ffprobe cannot confirm — a missing tool, a read error, another
// container or codec — counts as not playable, which keeps the file on the
// playback-copy path that works for every format.
func WebPlayable(ctx context.Context, path, filename string) bool {
	if !directPlayableName(filename) {
		return false
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, webPlayableProbeTimeout)
	defer cancel()
	// The MP4 demuxer is forced and only local files may be opened, so a file
	// that merely carries an .mp4 name (a playlist, for example) cannot make
	// the probe reach anything else.
	command := exec.CommandContext(ctx, ffprobe,
		"-v", "error", "-protocol_whitelist", "file", "-f", "mov",
		"-show_entries", "format=format_name:format_tags=major_brand:"+
			"stream=codec_type,codec_name,pix_fmt:stream_disposition=attached_pic",
		"-of", "json", path)
	output, err := command.Output()
	if err != nil {
		return false
	}
	return webPlayableReport(output)
}

// directPlayableName reports whether a file or storage key carries one of the
// MP4 extensions a directly playable original must have.
func directPlayableName(filename string) bool {
	extension := strings.ToLower(filepath.Ext(filename))
	return extension == ".mp4" || extension == ".m4v"
}

// probeReport is the part of ffprobe's JSON output WebPlayable and the
// playback encoder read.
type probeReport struct {
	Streams []struct {
		CodecType   string `json:"codec_type"`
		CodecName   string `json:"codec_name"`
		PixFmt      string `json:"pix_fmt"`
		Width       int    `json:"width"`
		Height      int    `json:"height"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		Tags       struct {
			MajorBrand string `json:"major_brand"`
		} `json:"tags"`
	} `json:"format"`
}

// webPlayableReport applies the direct-play rules to an ffprobe report.
func webPlayableReport(output []byte) bool {
	var report probeReport
	if err := json.Unmarshal(output, &report); err != nil {
		return false
	}
	mp4 := false
	for _, name := range strings.Split(report.Format.FormatName, ",") {
		if strings.TrimSpace(name) == "mp4" {
			mp4 = true
		}
	}
	// The MP4 and QuickTime demuxers are one and the same; the brand tells a
	// QuickTime movie apart, and browsers outside Safari do not promise to
	// play those.
	if !mp4 || strings.EqualFold(strings.TrimSpace(report.Format.Tags.MajorBrand), "qt") {
		return false
	}
	videoChecked, audioChecked := false, false
	for _, stream := range report.Streams {
		switch stream.CodecType {
		case "video":
			if videoChecked || stream.Disposition.AttachedPic != 0 {
				continue
			}
			videoChecked = true
			if stream.CodecName != "h264" || (stream.PixFmt != "yuv420p" && stream.PixFmt != "yuvj420p") {
				return false
			}
		case "audio":
			if audioChecked {
				continue
			}
			audioChecked = true
			if stream.CodecName != "aac" && stream.CodecName != "mp3" {
				return false
			}
		}
	}
	return videoChecked
}
