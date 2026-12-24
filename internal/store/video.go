package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/es94111/vidora/internal/db"
)

// Video reads and the library filter, mirrored from vidora/store.py.

// Tag limits.
const (
	MaxTags      = 20
	MaxTagLength = 40
)

// LibraryQuery is the filter set shared by the video list and its count.
//
// A nil field means "not filtered", which is different from an empty string:
// clearing a search must show everything, while searching for "" must not.
type LibraryQuery struct {
	FolderID *string
	Archived *bool
	Owner    *string
	Search   string
	Tags     []string
	TagMode  string
	Limit    int
	Offset   int
}

// FilterTags validates and normalises a tag list the way clean_tags does.
//
// A wrong type is an error rather than an empty list, because clearing a filter
// and clearing a video's tags must never be confused.
func FilterTags(values []string) ([]string, error) {
	tags := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		tag := strings.Join(strings.Fields(value), " ")
		if runes := []rune(tag); len(runes) > MaxTagLength {
			tag = string(runes[:MaxTagLength])
		}
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		tags = append(tags, tag)
		if len(tags) >= MaxTags {
			break
		}
	}
	return tags, nil
}

// libraryFilters builds the shared WHERE clause and its arguments.
func (s *Store) libraryFilters(query LibraryQuery) (string, []any, error) {
	clauses := make([]string, 0, 5)
	args := make([]any, 0, 8)
	if query.Owner != nil {
		clauses = append(clauses, "v.owner = ?")
		args = append(args, *query.Owner)
	}
	if query.FolderID != nil {
		clauses = append(clauses, "v.folder_id = ?")
		args = append(args, *query.FolderID)
	}
	if query.Archived != nil {
		clauses = append(clauses, "COALESCE(f.archived, 0) = ?")
		args = append(args, boolInt(*query.Archived))
	}
	// Whitespace is collapsed before the LIKE so " a  b " searches for "a b".
	search := strings.Join(strings.Fields(query.Search), " ")
	if runes := []rune(search); len(runes) > 120 {
		search = string(runes[:120])
	}
	if search != "" {
		escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(search)
		pattern := "%" + escaped + "%"
		clauses = append(clauses, "("+db.LikeText(s.db, "v.title")+
			" OR "+db.LikeText(s.db, "COALESCE(v.translated_title, '')")+
			" OR "+db.LikeText(s.db, "COALESCE(v.filename, '')")+
			" OR "+db.LikeText(s.db, "COALESCE(v.source_url, '')")+")")
		args = append(args, pattern, pattern, pattern, pattern)
	}
	wanted, err := FilterTags(query.Tags)
	if err != nil {
		return "", nil, err
	}
	if len(wanted) > 0 {
		mode := query.TagMode
		if mode == "" {
			mode = "and"
		}
		if mode != "and" && mode != "or" {
			return "", nil, validationf("標籤篩選模式不正確。")
		}
		foldedTag := db.LowerASCII(s.db, "?")
		tagTable := "EXISTS (SELECT 1 FROM json_each(v.tags_json) jt WHERE " + db.LowerASCII(s.db, "jt.value")
		placeholders := make([]string, 0, len(wanted))
		for _, tag := range wanted {
			placeholders = append(placeholders, foldedTag)
			args = append(args, tag)
		}
		var test string
		if mode == "or" {
			test = tagTable + " IN (" + strings.Join(placeholders, ", ") + "))"
		} else {
			tests := make([]string, 0, len(wanted))
			for range wanted {
				tests = append(tests, tagTable+" = "+foldedTag+")")
			}
			test = strings.Join(tests, " AND ")
		}
		clauses = append(clauses, "("+test+")")
	}
	if len(clauses) == 0 {
		return "", args, nil
	}
	return "WHERE " + strings.Join(clauses, " AND "), args, nil
}

// rowMap converts the current row into a column-name keyed map, mirroring the
// “sqlite3.Row“ dictionaries the Python handlers pass around.
func rowMap(rows *sql.Rows) (map[string]any, error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]any, len(columns))
	targets := make([]any, len(columns))
	for index := range values {
		targets[index] = &values[index]
	}
	if err := rows.Scan(targets...); err != nil {
		return nil, err
	}
	row := make(map[string]any, len(columns))
	for index, name := range columns {
		if name == "vidora_ordinal" {
			continue
		}
		value := values[index]
		if raw, ok := value.([]byte); ok {
			value = string(raw)
		}
		row[name] = value
	}
	return row, nil
}

// jsonLoads mirrors store._loads: unparsable or null becomes the fallback.
func jsonLoads(value any, fallback any) any {
	text, ok := value.(string)
	if !ok {
		return fallback
	}
	var parsed any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return fallback
	}
	if parsed == nil {
		return fallback
	}
	return parsed
}

func jsonArray(value any) []any {
	parsed := jsonLoads(value, []any{})
	if items, ok := parsed.([]any); ok {
		return items
	}
	return []any{}
}

func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

// decodeVideo turns a videos row into the shape the API returns.
//
// It deliberately mirrors every quirk of store._decode_video, including the raw
// “language_ids_json“ string that stays in the payload: the frontend reads it
// directly and dropping it would be a silent contract change.
func decodeVideo(row map[string]any) (map[string]any, error) {
	video := make(map[string]any, len(row)+4)
	for key, value := range row {
		video[key] = value
	}
	saved, ok := jsonLoads(video["settings_json"], map[string]any{}).(map[string]any)
	if !ok {
		saved = map[string]any{}
	}
	delete(video, "settings_json")
	if _, present := saved["caption_language_override"]; !present {
		mode := textOf(saved["caption_mode"])
		var override any
		if mode == "original" || mode == "translated" {
			override = mode
		}
		saved["caption_language_override"] = override
	}
	settings := DefaultSettings()
	for key, value := range saved {
		settings[key] = value
	}
	video["settings"] = settings

	language, err := DescribeLanguageSelection(
		textOf(video["language_mode"]),
		languageIDs(video["language_ids_json"]),
		textOf(video["detected_language"]),
	)
	if err != nil {
		return nil, err
	}
	video["language"] = language

	tags := jsonArray(video["tags_json"])
	delete(video, "tags_json")
	video["tags"] = tags
	video["has_media"] = textOf(video["media_key"]) != ""
	video["exports"] = []any{}
	video["favorite"] = toInt(video["favorite"]) != 0
	video["folder_archived"] = toInt(video["folder_archived"]) != 0
	video["media_web_playable"] = playsDirectly(toInt(video["media_web_playable"]), textOf(video["media_key"]))
	return video, nil
}

// languageIDs reads the stored id list, treating a non-array as empty.
func languageIDs(value any) []string {
	items := jsonArray(value)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, textOf(item))
	}
	return ids
}

func toInt(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		// Request bodies keep numbers as json.Number so integer fields can
		// reject a stray decimal point, so read that form here too.
		if parsed, err := typed.Int64(); err == nil {
			return parsed
		}
		if parsed, err := typed.Float64(); err == nil {
			return int64(parsed)
		}
		return 0
	case bool:
		if typed {
			return 1
		}
		return 0
	case string:
		var parsed int64
		if _, err := fmt.Sscan(typed, &parsed); err == nil {
			return parsed
		}
		return 0
	default:
		return 0
	}
}

// CountVideos counts the videos a filter selects.
func (s *Store) CountVideos(ctx context.Context, query LibraryQuery) (int, error) {
	where, args, err := s.libraryFilters(query)
	if err != nil {
		return 0, err
	}
	statement := "SELECT COUNT(*) FROM videos v LEFT JOIN folders f ON f.id = v.folder_id"
	if where != "" {
		statement += " " + where
	}
	var total int
	if err := s.db.QueryRowContext(ctx, statement, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// ListVideos returns the library rows a filter selects.
//
// A folder scope uses the manual order the interface drags into; an unscoped
// list keeps the recent/favourite order, because those are two different
// questions and one order cannot answer both.
func (s *Store) ListVideos(ctx context.Context, query LibraryQuery) ([]map[string]any, error) {
	where, args, err := s.libraryFilters(query)
	if err != nil {
		return nil, err
	}
	order := "v.favorite DESC, v.last_played_ms DESC, v.created_at DESC, v." + db.Ordinal(s.db) + " DESC"
	if query.FolderID != nil {
		order = "v.folder_position ASC, v.created_at ASC, v.id ASC"
	}
	statement := "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived, " +
		"(SELECT COUNT(*) FROM transcript_segments s WHERE s.video_id = v.id) AS segment_count " +
		"FROM videos v LEFT JOIN folders f ON f.id = v.folder_id"
	if where != "" {
		statement += " " + where
	}
	statement += " ORDER BY " + order
	if query.Limit != 0 {
		limit := query.Limit
		if limit < 1 {
			limit = 1
		}
		if limit > 1000 {
			limit = 1000
		}
		offset := query.Offset
		if offset < 0 {
			offset = 0
		}
		statement += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	} else {
		// 無上限請求的安全天花板（第 6 輪爆炸 #1）：單一請求不得撈出
		// owner 全部影片與其相關子查詢。
		statement += " LIMIT 2000"
	}
	videos := make([]map[string]any, 0, 16)
	// 字幕預設值必須在開啟 rows 之前一次載入完畢：連線池只有一條連線，
	// rows 開啟期間再向 s.db 查詢會要到第二條連線而永久死結。
	defaultsByOwner := map[string]map[string]any{}
	if query.Owner != nil {
		if *query.Owner != "" {
			defaults, err := s.captionDefaultsForOwner(ctx, *query.Owner)
			if err != nil {
				return nil, err
			}
			defaultsByOwner[*query.Owner] = defaults
		}
	} else {
		all, err := s.captionDefaultsAll(ctx)
		if err != nil {
			return nil, err
		}
		defaultsByOwner = all
	}
	err = s.query(ctx, statement, args, func(rows *sql.Rows) error {
		row, err := rowMap(rows)
		if err != nil {
			return err
		}
		video, err := decodeVideo(row)
		if err != nil {
			return err
		}
		applyCaptionDefaults(video, defaultsByOwner[textOf(video["owner"])])
		videos = append(videos, video)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return videos, nil
}

// GetVideo returns one video, or ErrNotFound when it is missing or the owner
// does not match.
func (s *Store) GetVideo(ctx context.Context, videoID string, owner *string) (map[string]any, error) {
	return s.getVideo(ctx, videoID, owner, true)
}

func (s *Store) getVideo(ctx context.Context, videoID string, owner *string, applySharedStyle bool) (map[string]any, error) {
	statement := "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived " +
		"FROM videos v LEFT JOIN folders f ON f.id = v.folder_id WHERE v.id = ?"
	args := []any{videoID}
	if owner != nil {
		statement += " AND v.owner = ?"
		args = append(args, *owner)
	}
	var video map[string]any
	err := s.query(ctx, statement, args, func(rows *sql.Rows) error {
		row, err := rowMap(rows)
		if err != nil {
			return err
		}
		video, err = decodeVideo(row)
		return err
	})
	if err != nil {
		return nil, err
	}
	if video == nil {
		return nil, ErrNotFound
	}
	if applySharedStyle {
		defaults, err := s.captionDefaultsForOwner(ctx, textOf(video["owner"]))
		if err != nil {
			return nil, err
		}
		applyCaptionDefaults(video, defaults)
	}
	return video, nil
}
