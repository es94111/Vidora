package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

func TestPostgresSubtitleArchivePreservesLegacyResponses(t *testing.T) {
	ctx := context.Background()
	handle, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	owner := "owner@example.test"
	other := "another@example.test"
	const videoID = "video"
	const original = "重譯\t測試\n換行\x00\\N"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := handle.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO videos(id, owner, title, settings_json, created_at, current_subtitle_revision) VALUES (?, ?, 'demo', '{}', ?, 2)", videoID, owner, Now())
	exec(`INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker)
		VALUES (?, 0, 2, 10, ?, '', '[{"word":"字","start_ms":2,"end_ms":10}]', '旁白')`, videoID, original)
	exec(`INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker)
		SELECT ?, n, n*12, n*12+10, '原文 ' || n, '翻譯 ' || n, '[]', '' FROM generate_series(1,128) n`, videoID)
	exec(`INSERT INTO translation_cues(video_id, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json)
		VALUES (?, 0, 2, 10, ?, '[1]', '[]')`, videoID, "甲\n乙\\t")
	exec(`INSERT INTO transcript_versions(id, video_id, owner, kind, revision, source_version, reason, created_at)
		VALUES ('legacy', ?, ?, 'archived', 1, 1, 'retranslate', ?)`, videoID, owner, Now())
	exec(`INSERT INTO transcript_version_segments(version_id, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker)
		SELECT 'legacy', ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker FROM transcript_segments WHERE video_id = ?`, videoID)
	exec(`INSERT INTO transcript_version_translation_cues(version_id, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json)
		SELECT 'legacy', ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json FROM translation_cues WHERE video_id = ?`, videoID)
	store := New(handle)
	for range 2 {
		if err := store.tx(ctx, func(tx *sql.Tx) error {
			if _, err := store.archiveSubtitles(tx, videoID, ArchiveRetranslate, 0); err != nil {
				return err
			}
			return bumpSubtitleRevision(tx, videoID)
		}); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := store.GetTranscriptVersion(ctx, videoID, "legacy", &owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy["segments"].([]any)) != 129 || len(legacy["translation_cues"].([]any)) != 1 {
		t.Fatal("invalid legacy subtitle fixture counts")
	}
	versions, err := store.ListTranscriptVersions(ctx, videoID, &owner)
	if err != nil || len(versions) != 3 {
		t.Fatalf("version count = %d, %v", len(versions), err)
	}
	for _, version := range versions {
		id := version["id"].(string)
		if version["segment_count"] != int64(129) || version["translation_cue_count"] != int64(1) {
			t.Fatalf("incorrect archive counts for %s", id)
		}
		found, err := store.GetTranscriptVersion(ctx, videoID, id, &owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"segments", "translation_cues"} {
			if !reflect.DeepEqual(found[field], legacy[field]) {
				t.Fatalf("archive response for %s differs from legacy %s", id, field)
			}
		}
		if _, err := store.GetTranscriptVersion(ctx, videoID, id, &other); !errors.Is(err, ErrNotFound) {
			t.Fatalf("another owner can read %s: %v", id, err)
		}
	}
	var blocks, refs, oldRows int
	if err := handle.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM transcript_archive_blocks),
		(SELECT COUNT(*) FROM transcript_archive_refs), (SELECT COUNT(*) FROM transcript_version_segments)`).Scan(&blocks, &refs, &oldRows); err != nil {
		t.Fatal(err)
	}
	if blocks != 3 || refs != 6 || oldRows != 129 {
		t.Fatalf("blocks=%d refs=%d legacy segments=%d", blocks, refs, oldRows)
	}
	exec("DELETE FROM videos WHERE id = ?", videoID)
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM transcript_archive_blocks").Scan(&blocks); err != nil || blocks != 0 {
		t.Fatalf("deleting the video left %d archive blocks: %v", blocks, err)
	}
}

func TestDecodeSubtitleArchiveNullAndLiteralEscape(t *testing.T) {
	row, err := decodeSubtitleArchiveRow("2\t5\t10\t\\N\t\\\\N\t[]\t", archiveSegments)
	if err != nil || row["source_text"] != nil || row["translated_text"] != `\N` || row["speaker"] != "" {
		t.Fatalf("archive field decode disagrees with PostgreSQL COPY text: %#v, %v", row, err)
	}
}
