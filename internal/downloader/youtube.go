package downloader

import (
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// youtubeVideoID is YOUTUBE_VIDEO_ID: the only shape yt-dlp is ever asked for.
var youtubeVideoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// PublicYouTubeURL rebuilds the URL from an ID. Never forward credentials, playlist parameters, tracking
// data, an arbitrary host, or an extractor option from the browser.
func PublicYouTubeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	var id string
	switch strings.ToLower(u.Host) {
	case "youtu.be":
		id = strings.TrimPrefix(u.Path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "www.youtube-nocookie.com", "youtube-nocookie.com":
		if u.Path == "/watch" {
			id = u.Query().Get("v")
		} else {
			kind, value, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
			if kind == "shorts" || kind == "live" || kind == "embed" {
				id = value
			}
		}
	}
	if !youtubeVideoID.MatchString(id) {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + id
}

// isYouTubeHost reports whether hostname belongs to YouTube, so the importer
// never hands an arbitrary URL to the extractor.
func isYouTubeHost(hostname string) bool {
	switch {
	case hostname == "youtube.com", strings.HasSuffix(hostname, ".youtube.com"):
		return true
	case hostname == "youtube-nocookie.com", strings.HasSuffix(hostname, ".youtube-nocookie.com"):
		return true
	case hostname == "youtu.be":
		return true
	}
	return false
}

// IsYouTubePlaylistURL reports whether raw is a YouTube URL carrying a list.
func IsYouTubePlaylistURL(raw string) bool {
	parts, err := urlsplit(raw, "")
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimRight(parts.hostname(), "."))
	if !isYouTubeHost(host) {
		return false
	}
	return len(queryValues(parts.query)["list"]) > 0
}

// YouTubeSingleVideoURL returns the canonical single-video target of a playlist
// URL, or false when the URL carries no valid video id.
func YouTubeSingleVideoURL(raw string) (string, bool) {
	if !IsYouTubePlaylistURL(raw) {
		return "", false
	}
	parts, err := urlsplit(raw, "")
	if err != nil {
		return "", false
	}
	values := queryValues(parts.query)
	videoID := ""
	if len(values["v"]) > 0 {
		videoID = values["v"][0]
	}
	if strings.ToLower(parts.hostname()) == "youtu.be" {
		videoID = strings.Split(strings.Trim(parts.path, "/"), "/")[0]
	}
	if !youtubeVideoID.MatchString(videoID) {
		return "", false
	}
	return "https://www.youtube.com/watch?v=" + videoID, true
}

// isYouTubeImageHost reports whether hostname may serve a thumbnail.
func isYouTubeImageHost(hostname string) bool {
	switch {
	case hostname == "ytimg.com", strings.HasSuffix(hostname, ".ytimg.com"):
		return true
	case hostname == "ggpht.com", strings.HasSuffix(hostname, ".ggpht.com"):
		return true
	}
	return false
}

// YouTubeThumbnailURL keeps an HTTPS YouTube image URL and otherwise falls back
// to the public hqdefault image, so a metadata URL can never become page HTML.
func YouTubeThumbnailURL(value, videoID string) string {
	if parts, err := urlsplit(value, ""); err == nil {
		port, portErr := parts.port()
		if parts.scheme == "https" && !parts.credentials() && portErr == nil &&
			(port == nil || *port == 443) && isYouTubeImageHost(strings.ToLower(parts.hostname())) {
			return urlunsplit(parts)
		}
	}
	return "https://i.ytimg.com/vi/" + videoID + "/hqdefault.jpg"
}

// LimitFilter returns yt-dlp's match filter: the message to report when the
// already known metadata exceeds a limit, or "" to allow the download.
func LimitFilter(maxBytes, maxDurationMS int64) func(info map[string]any) string {
	return func(info map[string]any) string {
		duration := numberOrZero(info["duration"])
		if maxDurationMS != 0 && duration*1000 > float64(maxDurationMS) {
			return DurationLimitMessage
		}
		size := numberOrZero(info["filesize"])
		if size == 0 {
			size = numberOrZero(info["filesize_approx"])
		}
		if maxBytes != 0 && size > float64(maxBytes) {
			return SizeLimitMessage
		}
		return ""
	}
}

// numberOrZero is Python's `float(value or 0)`: a falsy value becomes zero and
// an unparsable one is treated as zero instead of failing the filter.
func numberOrZero(value any) float64 {
	if !truthy(value) {
		return 0
	}
	parsed, ok := floatValue(value)
	if !ok {
		return 0
	}
	return parsed
}

// floatValue is Python's float() over a JSON value.
func floatValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

// truthy mirrors Python truthiness for the JSON values a yt-dlp info dict holds.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case json.Number:
		parsed, err := typed.Float64()
		return err == nil && parsed != 0
	case float64:
		return typed != 0
	case float32:
		return typed != 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	}
	return true
}

// durationMilliseconds converts a yt-dlp duration in seconds to a non-negative
// millisecond count, or false when the value cannot be used.
func durationMilliseconds(value any) (int64, bool) {
	seconds, ok := floatValue(value)
	if !ok || math.IsInf(seconds, 0) || math.IsNaN(seconds) || seconds < 0 {
		return 0, false
	}
	// Python's round() breaks a tie towards the even millisecond.
	return int64(math.RoundToEven(seconds * 1000)), true
}
