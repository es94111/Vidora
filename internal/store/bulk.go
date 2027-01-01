package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
)

// Saving subtitles writes many rows at once. The application has a single database
// connection, and the database may be on another machine: a statement per row made a long
// recording hold that connection for minutes, and everything else waited.

// bulkValues bounds what one statement binds. SQLite may allow as few as 999.
const bulkValues = 900

// bulkExec runs a statement over many rows, as few at a time as the bound allows. Each
// row is written as the group of placeholders, in order.
func bulkExec(tx *sql.Tx, before, group, after string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	for chunk := range slices.Chunk(rows, bulkValues/len(rows[0])) {
		args := make([]any, 0, len(chunk)*len(rows[0]))
		for _, row := range chunk {
			args = append(args, row...)
		}
		if _, err := tx.Exec(before+strings.Repeat(group+", ", len(chunk)-1)+group+after, args...); err != nil {
			return err
		}
	}
	return nil
}

func bulkInsert(tx *sql.Tx, table, columns string, rows [][]any) error {
	return bulkExec(tx, "INSERT INTO "+table+"("+columns+") VALUES ",
		"("+placeholders(strings.Count(columns, ",")+1)+")", "", rows)
}

// bulkColumn is a column to update, with its type: PostgreSQL cannot tell it from a list
// of values.
type bulkColumn struct{ name, kind string }

var (
	sourceColumn      = bulkColumn{"source_text", "TEXT"}
	translationColumn = bulkColumn{"translated_text", "TEXT"}
	timingsColumn     = bulkColumn{"word_timings_json", "TEXT"}
	ordinalColumn     = bulkColumn{"ordinal", "BIGINT"}
)

// bulkUpdate sets the columns of the rows whose id leads each list of values.
func bulkUpdate(tx *sql.Tx, table string, columns []bulkColumn, rows [][]any) error {
	set, group := make([]string, len(columns)), "(CAST(? AS BIGINT)"
	for i, column := range columns {
		set[i] = column.name + " = fresh.column" + intString(int64(i+2))
		group += ", CAST(? AS " + column.kind + ")"
	}
	return bulkExec(tx, "UPDATE "+table+" SET "+strings.Join(set, ", ")+" FROM (VALUES ", group+")",
		") AS fresh WHERE "+table+".id = fresh.column1", rows)
}

func bulkDelete(tx *sql.Tx, table string, ids []int64) error {
	rows := make([][]any, len(ids))
	for i, id := range ids {
		rows[i] = []any{id}
	}
	return bulkExec(tx, "DELETE FROM "+table+" WHERE id IN (", "?", ")", rows)
}

const segmentColumns = "video_id, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker"

// segmentIDs maps the live segments of a video from their ordinal to their id.
func segmentIDs(tx *sql.Tx, videoID string) (map[int]int64, error) {
	rows, err := tx.Query("SELECT id, ordinal FROM transcript_segments WHERE video_id = ?", videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[int]int64{}
	for rows.Next() {
		var id int64
		var ordinal int
		if err := rows.Scan(&id, &ordinal); err != nil {
			return nil, err
		}
		ids[ordinal] = id
	}
	return ids, rows.Err()
}

// cueBatch collects translated cues to write together.
type cueBatch struct {
	videoID string
	rows    [][]any
}

func (b *cueBatch) add(ordinal int, cue TranslationCueInput) error {
	start, end := int64(0), int64(0)
	if cue.StartMs != nil {
		start = *cue.StartMs
	}
	if cue.EndMs != nil {
		end = *cue.EndMs
	}
	segments, err := json.Marshal(cue.SourceSegmentIDs)
	if err != nil {
		return err
	}
	ranges, err := json.Marshal(cue.SourceWordRanges)
	if err != nil {
		return err
	}
	b.rows = append(b.rows, []any{b.videoID, ordinal, start, end, cue.Text, string(segments), string(ranges)})
	return nil
}

func (b *cueBatch) write(tx *sql.Tx) error {
	return bulkInsert(tx, "translation_cues",
		"video_id, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json", b.rows)
}

// insertTranslationCue writes one translated cue.
func insertTranslationCue(tx *sql.Tx, videoID string, ordinal int, cue TranslationCueInput) error {
	batch := cueBatch{videoID: videoID}
	if err := batch.add(ordinal, cue); err != nil {
		return err
	}
	return batch.write(tx)
}

// normalizeCueOrdinals renumbers cues by their position in time.
func normalizeCueOrdinals(tx *sql.Tx, videoID string) error {
	rows, err := tx.Query(
		"SELECT id, ordinal FROM translation_cues WHERE video_id = ? ORDER BY start_ms, end_ms, id", videoID)
	if err != nil {
		return err
	}
	defer rows.Close()
	moved := [][]any{}
	for position := int64(0); rows.Next(); position++ {
		var id, ordinal int64
		if err := rows.Scan(&id, &ordinal); err != nil {
			return err
		}
		if ordinal != position {
			moved = append(moved, []any{id, position})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return bulkUpdate(tx, "translation_cues", []bulkColumn{ordinalColumn}, moved)
}
