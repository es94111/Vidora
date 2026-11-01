package store

import (
	"context"
	"database/sql"
)

// Folder reads, mirrored from vidora/store.py.
//
// The summary columns come from one shared query so a folder's counts are
// computed by the database rather than by counting rows in Go: the list and the
// detail view then cannot disagree.

const folderSummarySQL = "SELECT f.*, COUNT(v.id) AS video_count, " +
	"COALESCE(SUM(v.duration_ms), 0) AS total_duration_ms, " +
	"COALESCE(SUM(v.media_size_bytes), 0) AS media_size_bytes, " +
	"COALESCE(SUM(CASE WHEN v.media_key IS NOT NULL AND v.media_key != '' THEN 1 ELSE 0 END), 0) " +
	"AS playable_count FROM folders f LEFT JOIN videos v ON v.folder_id = f.id "

// ListFolders returns every visible folder with its summary counts.
//
// “archived“ is a pointer so "all folders" and "the archived ones" stay
// distinguishable; an unset filter must not behave like “archived = false“.
func (s *Store) ListFolders(ctx context.Context, archived *bool, owner *string) ([]map[string]any, error) {
	statement := folderSummarySQL
	args := make([]any, 0, 2)
	clauses := make([]string, 0, 2)
	if owner != nil {
		clauses = append(clauses, "f.owner = ?")
		args = append(args, *owner)
	}
	if archived != nil {
		clauses = append(clauses, "f.archived = ?")
		args = append(args, boolInt(*archived))
	}
	if len(clauses) > 0 {
		statement += "WHERE " + joinClauses(clauses) + " "
	}
	statement += "GROUP BY f.id ORDER BY f.archived ASC, f.name COLLATE NOCASE ASC"
	folders := make([]map[string]any, 0, 8)
	err := s.query(ctx, statement, args, func(rows *sql.Rows) error {
		folder, err := rowMap(rows)
		if err != nil {
			return err
		}
		folder["archived"] = toInt(folder["archived"]) != 0
		folders = append(folders, folder)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return folders, nil
}

// GetFolder returns one folder with its summary, or ErrNotFound.
func (s *Store) GetFolder(ctx context.Context, folderID string, owner *string) (map[string]any, error) {
	statement := folderSummarySQL + "WHERE f.id = ?"
	args := []any{folderID}
	if owner != nil {
		statement += " AND f.owner = ?"
		args = append(args, *owner)
	}
	statement += " GROUP BY f.id"
	var folder map[string]any
	err := s.query(ctx, statement, args, func(rows *sql.Rows) error {
		row, err := rowMap(rows)
		if err != nil {
			return err
		}
		row["archived"] = toInt(row["archived"]) != 0
		folder = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	if folder == nil {
		return nil, ErrNotFound
	}
	return folder, nil
}

// joinClauses joins WHERE fragments with AND.
func joinClauses(clauses []string) string {
	joined := ""
	for index, clause := range clauses {
		if index > 0 {
			joined += " AND "
		}
		joined += clause
	}
	return joined
}
