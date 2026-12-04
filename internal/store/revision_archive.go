package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/es94111/vidora/internal/db"
	"github.com/klauspost/compress/zstd"
)

const (
	archiveSegments = 1
	archiveCues     = 2
	archiveRows     = 128
	archiveCutoff   = 8 << 20
	archiveMaxFrame = 128 << 20
)

var archiveEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
})

var archiveDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(archiveMaxFrame))
})

const archivedSegmentColumns = "ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker"
const archivedCueColumns = "ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json"

var archiveTextEncode = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`, "\b", `\b`, "\f", `\f`, "\v", `\v`)
var archiveTextDecode = strings.NewReplacer(`\\`, `\`, `\t`, "\t", `\n`, "\n", `\r`, "\r", `\b`, "\b", `\f`, "\f", `\v`, "\v")

// A block uses PostgreSQL COPY text for the subtitle fields. The original
// row IDs belong to their version, so they are stored separately from the
// content shared by versions of the same video.
type subtitleArchiveBlock struct {
	digest  [sha256.Size]byte
	payload []byte
	ids     []byte
	rows    int
}

func captureSubtitleArchive(tx *sql.Tx, query, videoID string, columns int) ([]subtitleArchiveBlock, int, error) {
	encoder, err := archiveEncoder()
	if err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(query, videoID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var blocks []subtitleArchiveBlock
	var body, ids bytes.Buffer
	var count, inBlock int
	flush := func() {
		if inBlock == 0 {
			return
		}
		blocks = append(blocks, subtitleArchiveBlock{sha256.Sum256(body.Bytes()),
			encoder.EncodeAll(body.Bytes(), nil), encoder.EncodeAll(ids.Bytes(), nil), inBlock})
		body.Reset()
		ids.Reset()
		inBlock = 0
	}
	var id int64
	fields := make([]sql.NullString, columns)
	values := make([]any, columns+1)
	values[0] = &id
	for i := range fields {
		values[i+1] = &fields[i]
	}
	for rows.Next() {
		if err := rows.Scan(values...); err != nil {
			return nil, 0, err
		}
		if inBlock > 0 {
			ids.WriteByte('\n')
		}
		ids.WriteString(strconv.FormatInt(id, 10))
		for i, field := range fields {
			if i != 0 {
				body.WriteByte('\t')
			}
			if field.Valid {
				body.WriteString(archiveTextEncode.Replace(db.EncodePostgresText(field.String)))
			} else {
				body.WriteString(`\N`)
			}
		}
		body.WriteByte('\n')
		count++
		inBlock++
		if body.Len() > archiveMaxFrame {
			return nil, 0, errors.New("historical subtitle block is too large")
		}
		if inBlock == archiveRows || body.Len() >= archiveCutoff {
			flush()
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	flush()
	return blocks, count, nil
}

func archivePostgresSubtitles(tx *sql.Tx, videoID, versionID string) error {
	segments, segmentCount, err := captureSubtitleArchive(tx,
		"SELECT nextval(pg_get_serial_sequence('transcript_version_segments','id')), "+archivedSegmentColumns+
			" FROM transcript_segments WHERE video_id = ? ORDER BY ordinal", videoID, 7)
	if err != nil {
		return err
	}
	cues, cueCount, err := captureSubtitleArchive(tx,
		"SELECT nextval(pg_get_serial_sequence('transcript_version_translation_cues','id')), "+archivedCueColumns+
			" FROM translation_cues WHERE video_id = ? ORDER BY ordinal", videoID, 6)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO transcript_archive_versions(version_id, video_id, segment_count, cue_count) VALUES (?, ?, ?, ?)",
		versionID, videoID, segmentCount, cueCount); err != nil {
		return err
	}
	if err := insertSubtitleArchiveBlocks(tx, versionID, videoID, archiveSegments, segments); err != nil {
		return err
	}
	return insertSubtitleArchiveBlocks(tx, versionID, videoID, archiveCues, cues)
}

func insertSubtitleArchiveBlocks(tx *sql.Tx, versionID, videoID string, stream int, blocks []subtitleArchiveBlock) error {
	const batchSize = 128
	for start := 0; start < len(blocks); start += batchSize {
		batch := blocks[start:min(start+batchSize, len(blocks))]
		bodies := make([]any, 0, len(batch)*4)
		refs := make([]any, 0, len(batch)*7)
		for i := range batch {
			block := &batch[i]
			bodies = append(bodies, videoID, stream, block.digest[:], block.payload)
			refs = append(refs, versionID, videoID, stream, start+i, block.digest[:], block.ids, block.rows)
		}
		if _, err := tx.Exec("INSERT INTO transcript_archive_blocks(video_id, stream, digest, payload) VALUES "+
			strings.Repeat("(?, ?, ?, ?), ", len(batch)-1)+"(?, ?, ?, ?) ON CONFLICT DO NOTHING", bodies...); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO transcript_archive_refs(version_id, video_id, stream, part, digest, row_ids, row_count) VALUES "+
			strings.Repeat("(?, ?, ?, ?, ?, ?, ?), ", len(batch)-1)+"(?, ?, ?, ?, ?, ?, ?)", refs...); err != nil {
			return err
		}
	}
	return nil
}

func decodeSubtitleArchiveRows(decoder *zstd.Decoder, digest, payload, rowIDs []byte, want int, stream int) ([]map[string]any, error) {
	if want <= 0 || want > archiveRows {
		return nil, errors.New("invalid subtitle archive block count")
	}
	raw, err := decoder.DecodeAll(payload, nil)
	if err != nil || len(raw) == 0 || raw[len(raw)-1] != '\n' {
		return nil, errors.New("invalid subtitle archive block")
	}
	hash := sha256.Sum256(raw)
	if !bytes.Equal(hash[:], digest) {
		return nil, errors.New("subtitle archive block checksum does not match")
	}
	ids, err := decoder.DecodeAll(rowIDs, nil)
	if err != nil || len(ids) > archiveRows*21 {
		return nil, errors.New("invalid subtitle archive row IDs")
	}
	rows := bytes.Split(raw[:len(raw)-1], []byte{'\n'})
	identifiers := bytes.Split(ids, []byte{'\n'})
	if len(rows) != want || len(identifiers) != want {
		return nil, errors.New("subtitle archive row count does not match")
	}
	result := make([]map[string]any, 0, want)
	for index, rawRow := range rows {
		if _, err := strconv.ParseInt(string(identifiers[index]), 10, 64); err != nil {
			return nil, errors.New("invalid subtitle archive row ID")
		}
		row, err := decodeSubtitleArchiveRow(string(rawRow), stream)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, nil
}

func decodeSubtitleArchiveRow(raw string, stream int) (map[string]any, error) {
	fields := strings.Split(raw, "\t")
	expected := 7
	if stream == archiveCues {
		expected = 6
	}
	if len(fields) != expected {
		return nil, errors.New("invalid subtitle archive fields")
	}
	result := make(map[string]any, 7)
	for i, name := range []string{"ordinal", "start_ms", "end_ms"} {
		value, err := strconv.ParseInt(fields[i], 10, 64)
		if err != nil {
			return nil, errors.New("invalid subtitle archive ordinal or time code")
		}
		result[name] = value
	}
	text := func(index int) any {
		if fields[index] == `\N` {
			return nil
		}
		return db.DecodePostgresText(archiveTextDecode.Replace(fields[index]))
	}
	if stream == archiveCues {
		result["text"] = text(3)
		result["source_segment_ids"] = jsonLoads(text(4), []any{})
		result["source_word_ranges"] = jsonLoads(text(5), []any{})
		return result, nil
	}
	result["source_text"] = text(3)
	result["translated_text"] = text(4)
	result["word_timings"] = jsonLoads(text(5), []any{})
	result["speaker"] = text(6)
	return result, nil
}

func (s *Store) loadSubtitleArchive(ctx context.Context, videoID, versionID string, version map[string]any) (bool, error) {
	var segmentCount, cueCount int
	err := s.db.QueryRowContext(ctx, "SELECT segment_count, cue_count FROM transcript_archive_versions WHERE version_id = ? AND video_id = ?",
		versionID, videoID).Scan(&segmentCount, &cueCount)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	decoder, err := archiveDecoder()
	if err != nil {
		return true, err
	}
	segments, cues := make([]any, 0, min(segmentCount, 1024)), make([]any, 0, min(cueCount, 1024))
	err = s.query(ctx, `SELECT r.stream, r.digest, b.payload, r.row_ids, r.row_count
		FROM transcript_archive_refs r JOIN transcript_archive_blocks b
		ON b.video_id = r.video_id AND b.stream = r.stream AND b.digest = r.digest
		WHERE r.version_id = ? AND r.video_id = ? ORDER BY r.stream, r.part`, []any{versionID, videoID}, func(rows *sql.Rows) error {
		var stream, count int
		var digest, body, ids []byte
		if err := rows.Scan(&stream, &digest, &body, &ids, &count); err != nil {
			return err
		}
		if stream != archiveSegments && stream != archiveCues {
			return fmt.Errorf("unknown subtitle archive stream %d", stream)
		}
		contents, err := decodeSubtitleArchiveRows(decoder, digest, body, ids, count, stream)
		if err != nil {
			return err
		}
		for _, row := range contents {
			if stream == archiveSegments {
				segments = append(segments, row)
			} else {
				cues = append(cues, row)
			}
		}
		return nil
	})
	if err != nil {
		return true, err
	}
	if len(segments) != segmentCount || len(cues) != cueCount {
		return true, errors.New("subtitle archive version is incomplete")
	}
	sortArchive := func(rows []any) {
		sort.SliceStable(rows, func(i, j int) bool {
			return rows[i].(map[string]any)["ordinal"].(int64) < rows[j].(map[string]any)["ordinal"].(int64)
		})
	}
	sortArchive(segments)
	sortArchive(cues)
	version["segments"], version["translation_cues"] = segments, cues
	return true, nil
}
