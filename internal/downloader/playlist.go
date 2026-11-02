package downloader

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// PlaylistEntry is one importable position in a YouTube playlist.
type PlaylistEntry struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Position     int    `json:"position"`
	DurationMS   *int64 `json:"duration_ms"`
	ThumbnailURL string `json:"thumbnail_url"`
}

// SkippedEntry is a position that cannot be imported, with the reason a user
// sees in the preview.
type SkippedEntry struct {
	Position int    `json:"position"`
	Title    string `json:"title"`
	Reason   string `json:"reason"`
}

// Playlist is the preview of a YouTube playlist: what will be imported, what
// will not, and whether yt-dlp returned fewer positions than the playlist has.
type Playlist struct {
	Title        string          `json:"title"`
	Entries      []PlaylistEntry `json:"entries"`
	Skipped      []SkippedEntry  `json:"skipped_entries"`
	SkippedCount int             `json:"skipped_count"`
	Truncated    bool            `json:"truncated"`
	TotalCount   int             `json:"total_count"`
}

// The playlist refusals below are user-visible.
var (
	// ErrNotPlaylist refuses a URL whose extraction was not a playlist.
	ErrNotPlaylist = errors.New("這個網址不是可讀取的 YouTube 播放清單。")
	// ErrEmptyPlaylist refuses a playlist where every position was skipped.
	ErrEmptyPlaylist = errors.New("播放清單中沒有可匯入的影片。")
	// ErrNoPlayableFile refuses a download that produced nothing playable.
	ErrNoPlayableFile = errors.New("網址沒有提供可播放的影片檔案。")
	// ErrNothingDownloaded refuses an extraction that returned no information.
	ErrNothingDownloaded = errors.New("找不到可下載的影片。")
	// ErrMissingYtDlp reports a host without the extractor installed.
	ErrMissingYtDlp = errors.New("網址匯入需要 yt-dlp；請在部署環境安裝 yt-dlp 或改用內含 yt-dlp 的官方映像。")
)

// skippedReasons are the user-visible reasons a position is left out.
const (
	privateVideoReason   = "私人、已刪除或需要額外授權的影片，無法匯入。"
	missingIDReason      = "YouTube 未提供可匯入的影片識別碼。"
	duplicateVideoReason = "重複的影片，僅保留第一次出現的項目。"
	unavailableTitle     = "無法提供的影片"
)

// restrictedAvailability are the yt-dlp availability values that mean the video
// cannot be fetched without credentials.
var restrictedAvailability = map[string]bool{
	"private": true, "premium_only": true, "subscriber_only": true,
	"needs_auth": true, "unavailable": true,
}

// placeholderTitles are the titles yt-dlp gives a video it cannot describe.
var placeholderTitles = map[string]bool{"[private video]": true, "[deleted video]": true}

// maxPlaylistTitle is the title length the preview keeps, in characters.
const maxPlaylistTitle = 160

// BuildPlaylist turns a yt-dlp `--dump-single-json` result into the preview the
// API returns. It is pure so the Python fixture can be compared directly.
func BuildPlaylist(info map[string]any) (*Playlist, error) {
	raw, present := info["entries"]
	if !present || raw == nil {
		return nil, ErrNotPlaylist
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, ErrNotPlaylist
	}

	playlist := &Playlist{
		Title:     truncateRunes(cleanText(info["title"]), maxPlaylistTitle),
		Entries:   make([]PlaylistEntry, 0, len(items)),
		Skipped:   make([]SkippedEntry, 0),
		Truncated: false,
	}
	total, hasTotal := intValue(info["playlist_count"])
	if hasTotal && total < 0 {
		total, hasTotal = 0, true
	}
	seen := make(map[string]bool, len(items))
	for index, item := range items {
		position := index + 1
		entry, _ := item.(map[string]any)
		videoID := strings.TrimSpace(textOf(entry["id"]))
		title := truncateRunes(cleanText(entry["title"]), maxPlaylistTitle)

		reason := ""
		availability := textOf(entry["availability"])
		switch {
		case restrictedAvailability[availability] || placeholderTitles[strings.ToLower(title)]:
			reason = privateVideoReason
		case !youtubeVideoID.MatchString(videoID):
			reason = missingIDReason
		case seen[videoID]:
			reason = duplicateVideoReason
		}
		if reason != "" {
			name := title
			if name == "" {
				name = unavailableTitle
			}
			playlist.Skipped = append(playlist.Skipped, SkippedEntry{
				Position: position,
				Title:    name,
				Reason:   reason,
			})
			continue
		}
		seen[videoID] = true

		if title == "" {
			title = "YouTube 影片 " + videoID
		}
		entryDuration, ok := durationMilliseconds(entry["duration"])
		playlist.Entries = append(playlist.Entries, PlaylistEntry{
			ID:           videoID,
			Title:        title,
			URL:          "https://www.youtube.com/watch?v=" + videoID,
			Position:     position,
			DurationMS:   durationPointer(entryDuration, ok),
			ThumbnailURL: YouTubeThumbnailURL(textOf(entryThumbnail(entry)), videoID),
		})
	}

	if len(playlist.Entries) == 0 && len(playlist.Skipped) == 0 {
		return nil, ErrEmptyPlaylist
	}
	observed := len(playlist.Entries) + len(playlist.Skipped)
	playlist.SkippedCount = len(playlist.Skipped)
	if hasTotal {
		playlist.TotalCount = total
		playlist.Truncated = total > observed
	} else {
		playlist.TotalCount = observed
	}
	return playlist, nil
}

func durationPointer(milliseconds int64, ok bool) *int64 {
	if !ok {
		return nil
	}
	return &milliseconds
}

// entryThumbnail is `entry.get("thumbnail") or <last usable thumbnails url>`.
func entryThumbnail(entry map[string]any) any {
	if value := entry["thumbnail"]; truthy(value) {
		return value
	}
	items, _ := entry["thumbnails"].([]any)
	for index := len(items) - 1; index >= 0; index-- {
		candidate, ok := items[index].(map[string]any)
		if !ok {
			continue
		}
		if value := candidate["url"]; truthy(value) {
			return value
		}
	}
	return ""
}

// cleanText is `" ".join(str(value or "").split())`.
func cleanText(value any) string {
	return strings.Join(strings.Fields(textOf(value)), " ")
}

// textOf is `str(value)` for the JSON scalars a yt-dlp info dict holds, with None
// spelled as the empty string the way `value or ""` left it.
func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64)
	default:
		return ""
	}
}

// truncateRunes is Python's `value[:limit]`, which counts characters.
func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// intValue is Python's int() over a JSON value: floats truncate, numeric strings
// parse, and anything else is a failure rather than a zero.
func intValue(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return int(typed), true
	case json.Number:
		parsed, err := strconv.ParseFloat(typed.String(), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			if whole, err := strconv.ParseInt(typed.String(), 10, 64); err == nil {
				return int(whole), true
			}
			return 0, false
		}
		return int(parsed), true
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case string:
		whole, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}
		return int(whole), true
	}
	return 0, false
}
