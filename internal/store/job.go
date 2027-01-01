package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/db"
)

// Job lifecycle constants, kept byte-identical to vidora.store so a mixed
// deployment reads the same statuses.
const (
	MaxJobEventBytes        = 2000
	MaxJobDetailBytes       = 16000
	JobEventLevelDiagnostic = "diagnostic"
	LeaseSeconds            = 120
)

// JobStatuses and ActiveJobStatuses mirror the Python tuples.
var (
	JobStatuses       = []string{"queued", "running", "completed", "failed", "cancelled"}
	ActiveJobStatuses = []string{"queued", "running"}
)

// JobRuleError reports a rejected job operation. The message is the user-facing
// text Python raises as ValueError, kept verbatim so both implementations answer
// the same thing.
type JobRuleError struct{ Message string }

func (e *JobRuleError) Error() string { return e.Message }

func jobRule(format string, args ...any) error {
	return &JobRuleError{Message: fmt.Sprintf(format, args...)}
}

// JobOptions are the inputs of CreateJob, matching the keyword arguments of
// vidora.store.create_processing_job.
type JobOptions struct {
	VideoID       string
	Language      string
	AutoProcess   bool
	Owner         *string
	Kind          string
	Params        map[string]any
	Glossary      []any
	Corrections   any
	InputRevision *int64
	Attempt       int64
	Checkpoint    map[string]any
}

// ChapterJobParams freezes the provenance of a chapter generation request.
//
// Chapter generation arrives with the AI package (PR-10b). Until it is wired the
// seam is nil and a chapters job is refused instead of being created against
// inputs nobody validated, which is what the Python version checks first.
var ChapterJobParams func(ctx context.Context, tx *sql.Tx, videoID string, params map[string]any, owner *string) (map[string]any, error)

// LeaseExpiry renders the lease deadline exactly like vidora.store.lease_expiry.
func (s *Store) LeaseExpiry(seconds float64) string {
	if seconds <= 0 {
		seconds = LeaseSeconds
	}
	return FormatTimestamp(s.now().Add(time.Duration(seconds * float64(time.Second))))
}

// jobColumns is the projection every single-row read uses.
const jobColumns = "id, video_id, status, step, progress, language, auto_process, error, " +
	"created_at, updated_at, finished_at, kind, owner, input_revision, params_json, " +
	"glossary_json, attempt, lease_owner, lease_expires_at, checkpoint_json, " +
	"cancel_requested, result_asset_id, started_at, membership_cancel_on_requeue"

// JobPayload turns a processing_jobs row into the dict shape vidora.store's
// _decode_job returns, so fixtures compare field by field.
//
// membership_cancel_on_requeue stays the raw flag exactly like _decode_job; only
// the two columns Python coerces become real booleans.
func JobPayload(row map[string]any) map[string]any {
	if row == nil {
		return nil
	}
	payload := make(map[string]any, len(row)+3)
	for key, value := range row {
		payload[key] = value
	}
	payload["auto_process"] = toInt(row["auto_process"]) != 0
	payload["cancel_requested"] = toInt(row["cancel_requested"]) != 0
	kind := textOf(row["kind"])
	if kind == "" {
		kind = "pipeline"
	}
	payload["kind"] = kind
	payload["params"] = decodeJSONObject(row["params_json"])
	payload["glossary"] = decodeJSONArray(row["glossary_json"])
	payload["checkpoint"] = decodeJSONObject(row["checkpoint_json"])
	return payload
}

// decodeJSONObject parses a stored JSON object with numbers kept as
// json.Number, exactly like the request bodies the web layer decodes and
// Python's json.loads int/float distinction. A JSON integer must survive the
// row round-trip as an integer, or strict fields such as a chapter's
// expected_revision reject their own frozen input.
func decodeJSONObject(value any) map[string]any {
	decoded := map[string]any{}
	raw := textOf(value)
	if raw == "" {
		return decoded
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return map[string]any{}
	}
	return decoded
}

// decodeJSONArray is decodeJSONObject for a stored JSON list.
func decodeJSONArray(value any) []any {
	var decoded []any
	raw := textOf(value)
	if raw == "" {
		return []any{}
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil || decoded == nil {
		return []any{}
	}
	return decoded
}

// marshalJSON matches json.dumps(..., ensure_ascii=False): no HTML escaping, so
// a stored payload round-trips to the same bytes Python wrote.
func marshalJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

// txRow reads one row through a transaction handle. Statements inside a
// transaction must never go through the pool: the handle holds a single
// connection, so asking for a second one deadlocks.
func txRow(ctx context.Context, tx *sql.Tx, statement string, args ...any) (map[string]any, error) {
	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries, err := collectRows(rows)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil
	}
	return entries[0], nil
}

func txRows(ctx context.Context, tx *sql.Tx, statement string, args ...any) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectRows(rows)
}

func collectRows(rows *sql.Rows) ([]map[string]any, error) {
	result := make([]map[string]any, 0, 4)
	for rows.Next() {
		entry, err := rowMap(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

// CreateJob ports create_processing_job. It returns a *JobRuleError for the
// cases Python raises ValueError, so the HTTP layer can map them uniformly.
func (s *Store) CreateJob(ctx context.Context, opts JobOptions) (map[string]any, error) {
	kind := strings.TrimSpace(opts.Kind)
	if kind == "" {
		kind = "pipeline"
	}
	if len([]rune(kind)) > 40 {
		kind = string([]rune(kind)[:40])
	}
	jobID := newUUID()
	now := s.timestamp()
	var created bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		video, err := txRow(ctx, tx, "SELECT id, owner, current_subtitle_revision FROM videos WHERE id = ?", opts.VideoID)
		if err != nil {
			return err
		}
		if video == nil {
			return nil
		}
		owner := textOf(video["owner"])
		if opts.Owner != nil && owner != *opts.Owner {
			return nil
		}
		member, err := txRow(ctx, tx, "SELECT membership_role FROM admin_users WHERE email = ?", owner)
		if err != nil {
			return err
		}
		if member != nil && textOf(member["membership_role"]) == "guest" && access.Role(owner) == "" {
			return jobRule("登入訪客無法建立私人背景工作。")
		}
		inputRevision := toInt(video["current_subtitle_revision"])
		if opts.InputRevision != nil {
			inputRevision = *opts.InputRevision
		}
		glossary := opts.Glossary
		if glossary == nil {
			settings, err := txRow(ctx, tx, "SELECT settings_json FROM videos WHERE id = ?", opts.VideoID)
			if err != nil {
				return err
			}
			videoGlossary := []any{}
			if settings != nil {
				videoGlossary = anySlice(decodeJSONObject(settings["settings_json"])["glossary"])
			}
			glossary, err = s.effectiveGlossaryTx(ctx, tx, owner, videoGlossary)
			if err != nil {
				return err
			}
		}
		active, err := txRow(ctx, tx,
			"SELECT 1 WHERE EXISTS (SELECT 1 FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')) "+
				"OR EXISTS (SELECT 1 FROM job_stage_queue WHERE sync_video_id = ? AND sync_expires_at >= ?)",
			opts.VideoID, opts.VideoID, now)
		if err != nil {
			return err
		}
		if active != nil {
			return jobRule("這部影片已在處理中。")
		}
		payload := map[string]any{}
		for key, value := range opts.Params {
			payload[key] = value
		}
		if kind == "chapters" {
			if ChapterJobParams == nil {
				return jobRule("小節產生模組尚未載入。")
			}
			payload, err = ChapterJobParams(ctx, tx, opts.VideoID, payload, opts.Owner)
			if err != nil {
				return err
			}
			inputRevision = toInt(payload["source_revision"])
		}
		if opts.Corrections != nil {
			if _, seen := payload["corrections"]; !seen {
				payload["corrections"] = opts.Corrections
			}
		}
		checkpoint := opts.Checkpoint
		if checkpoint == nil {
			checkpoint = map[string]any{}
		}
		language := truncateRunes(strings.TrimSpace(opts.Language), 20)
		attempt := opts.Attempt
		if attempt < 0 {
			attempt = 0
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO processing_jobs(id, video_id, owner, kind, status, step, progress, language, "+
				"auto_process, input_revision, params_json, glossary_json, attempt, checkpoint_json, "+
				"created_at, updated_at) VALUES (?, ?, ?, ?, 'queued', '等待處理', 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			jobID, opts.VideoID, owner, kind, language, boolInt(opts.AutoProcess), inputRevision,
			marshalJSON(payload), marshalJSON(glossary), attempt, marshalJSON(checkpoint), now, now)
		if err != nil {
			if db.IsUniqueViolation(err) {
				return jobRule("這部影片已在處理中。")
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, s.stageSeedSQL("AND id = ?"), jobID); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil || !created {
		return nil, err
	}
	job, err := s.GetJob(ctx, jobID, nil)
	if err != nil {
		return nil, err
	}
	if _, err := s.AddJobEvent(ctx, jobID, "工作已排入佇列。", "info", textOf(job["step"]), MaxJobEventBytes); err != nil {
		return nil, err
	}
	return job, nil
}

func anySlice(value any) []any {
	switch typed := value.(type) {
	case []any:
		return typed
	case []string:
		items := make([]any, len(typed))
		for index, item := range typed {
			items[index] = item
		}
		return items
	}
	return []any{}
}

// UpdateJob ports update_processing_job: only status/step/progress/error are
// writable, and a terminal status stamps finished_at.
func (s *Store) UpdateJob(ctx context.Context, jobID string, values map[string]any) (map[string]any, error) {
	allowed := []string{"status", "step", "progress", "error"}
	updates := map[string]any{}
	for _, key := range allowed {
		if value, ok := values[key]; ok {
			updates[key] = value
		}
	}
	if status, ok := updates["status"]; ok {
		text := textOf(status)
		if !containsString(JobStatuses, text) {
			return nil, jobRule("工作狀態不正確。")
		}
		updates["status"] = text
	}
	if step, ok := updates["step"]; ok {
		updates["step"] = truncateRunes(textOf(step), 200)
	}
	if message, ok := updates["error"]; ok {
		updates["error"] = truncateRunes(textOf(message), 2000)
	}
	if progress, ok := updates["progress"]; ok {
		updates["progress"] = clampProgress(toInt(progress))
	}
	updates["updated_at"] = s.timestamp()
	keys := make([]string, 0, len(updates))
	for key := range updates {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	assignments := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys)+3)
	for _, key := range keys {
		assignments = append(assignments, key+" = ?")
		args = append(args, updates[key])
	}
	finished := ""
	if status, ok := updates["status"]; ok {
		if textOf(status) == "completed" || textOf(status) == "failed" || textOf(status) == "cancelled" {
			finished = s.timestamp()
		}
	}
	args = append(args, finished, finished, jobID)
	statement := "UPDATE processing_jobs SET " + strings.Join(assignments, ", ") +
		", finished_at = CASE WHEN ? != '' THEN ? ELSE finished_at END WHERE id = ?"
	result, err := s.db.ExecContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, nil
	}
	return s.GetJob(ctx, jobID, nil)
}

// GetJob reads one job, scoped to an owner when one is given.
func (s *Store) GetJob(ctx context.Context, jobID string, owner *string) (map[string]any, error) {
	statement := "SELECT " + jobColumns + " FROM processing_jobs WHERE id = ?"
	args := []any{jobID}
	if owner != nil {
		statement += " AND owner = ?"
		args = append(args, *owner)
	}
	row, err := s.getRow(ctx, statement, args...)
	if err != nil || row == nil {
		return nil, err
	}
	return JobPayload(row), nil
}

// LatestJob is the newest job of a video.
func (s *Store) LatestJob(ctx context.Context, videoID string, owner *string) (map[string]any, error) {
	statement := "SELECT " + jobColumns + " FROM processing_jobs WHERE video_id = ?"
	args := []any{videoID}
	if owner != nil {
		statement += " AND owner = ?"
		args = append(args, *owner)
	}
	statement += " ORDER BY created_at DESC, " + db.Ordinal(s.db) + " DESC LIMIT 1"
	row, err := s.getRow(ctx, statement, args...)
	if err != nil || row == nil {
		return nil, err
	}
	return JobPayload(row), nil
}

// HasActiveVideoJob includes older jobs even if a later job already finished.
func (s *Store) HasActiveVideoJob(ctx context.Context, videoID string, owner *string) (bool, error) {
	row, err := s.getRow(ctx, "SELECT id FROM processing_jobs WHERE video_id = ? AND status IN ('queued','running')"+ownerClause(owner)+" LIMIT 1", append([]any{videoID}, ownerArgs(owner)...)...)
	return row != nil, err
}

// ListJobs returns jobs newest-first, optionally only the active ones.
func (s *Store) ListJobs(ctx context.Context, activeOnly bool, owner *string) ([]map[string]any, error) {
	jobs, _, err := s.ListJobsPage(ctx, activeOnly, owner, 0, 0)
	return jobs, err
}

// ListJobsPage is ListJobs with a page: limit > 0 returns at most limit jobs
// after offset, newest first, with the total count; limit 0 returns all.
func (s *Store) ListJobsPage(ctx context.Context, activeOnly bool, owner *string, limit, offset int) ([]map[string]any, int, error) {
	clauses := []string{}
	args := []any{}
	if activeOnly {
		clauses = append(clauses, "j.status IN ('queued', 'running')")
	}
	if owner != nil {
		clauses = append(clauses, "j.owner = ?")
		args = append(args, *owner)
	}
	from := " FROM processing_jobs j JOIN videos v ON v.id = j.video_id"
	if len(clauses) > 0 {
		from += " WHERE " + strings.Join(clauses, " AND ")
	}
	statement := "SELECT j.*, v.title AS video_title, v.translated_title AS video_translated_title" + from +
		" ORDER BY j.created_at DESC, j.id DESC"
	pageArgs := args
	if limit > 0 {
		statement += " LIMIT ? OFFSET ?"
		pageArgs = append(append([]any{}, args...), limit, offset)
	}
	rows, err := s.getRows(ctx, statement, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	jobs := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, JobPayload(row))
	}
	total := len(jobs)
	if limit > 0 {
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*)"+from, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return jobs, total, nil
}

// AddJobEvent appends one redacted diagnostic line. It returns nil when the job
// is gone, matching the Python helper that never fails a caller's job.
func (s *Store) AddJobEvent(ctx context.Context, jobID, message, level, stage string, maxBytes int) (map[string]any, error) {
	text := strings.TrimSpace(Redact(message))
	if text == "" {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = MaxJobEventBytes
	}
	if len(text) > maxBytes {
		text = truncateBytes(text, maxBytes)
	}
	if level == "" {
		level = "info"
	}
	created := s.timestamp()
	var eventID int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		existing, err := txRow(ctx, tx, "SELECT 1 AS present FROM processing_jobs WHERE id = ?", jobID)
		if err != nil {
			return err
		}
		if existing == nil {
			return nil
		}
		eventID, err = db.InsertID(ctx, s.db, tx, "id",
			"INSERT INTO job_events(job_id, level, stage, message, created_at) VALUES (?, ?, ?, ?, ?)",
			jobID, truncateRunes(level, 20), truncateRunes(stage, 120), text, created)
		return err
	})
	if err != nil || eventID == 0 {
		return nil, err
	}
	return map[string]any{
		"id": eventID, "job_id": jobID, "level": truncateRunes(level, 20),
		"stage": truncateRunes(stage, 120), "message": text, "created_at": created,
	}, nil
}

// ListJobEvents returns a job's log oldest-first, capped at limit.
func (s *Store) ListJobEvents(ctx context.Context, jobID string, owner *string, limit int) ([]map[string]any, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 1000 {
		limit = 1000
	}
	statement := "SELECT e.id, e.job_id, e.level, e.stage, e.message, e.created_at " +
		"FROM job_events e JOIN processing_jobs j ON j.id = e.job_id WHERE e.job_id = ?"
	args := []any{jobID}
	if owner != nil {
		statement += " AND j.owner = ? AND e.level != ?"
		args = append(args, *owner, JobEventLevelDiagnostic)
	}
	statement += " ORDER BY e.id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.getRows(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	for left, right := 0, len(rows)-1; left < right; left, right = left+1, right-1 {
		rows[left], rows[right] = rows[right], rows[left]
	}
	return rows, nil
}

// VisitOwnedJobEvents exports the owner-visible events in append order. The
// upper ID fixes the export boundary without holding a read transaction while
// the client receives the file.
func (s *Store) VisitOwnedJobEvents(ctx context.Context, jobID, owner string, visit func(map[string]any) error) error {
	const fromOwnedJob = " FROM job_events e JOIN processing_jobs j ON j.id = e.job_id" +
		" WHERE e.job_id = ? AND j.owner = ? AND e.level != ?"
	args := []any{jobID, owner, JobEventLevelDiagnostic}
	var through int64
	if err := s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(e.id), 0)"+fromOwnedJob, args...).Scan(&through); err != nil {
		return err
	}
	statement := "SELECT e.id, e.level, e.stage, e.message, e.created_at" + fromOwnedJob +
		" AND e.id > ? AND e.id <= ? ORDER BY e.id LIMIT 200"
	var after int64
	for after < through {
		page, err := s.getRows(ctx, statement, jobID, owner, JobEventLevelDiagnostic, after, through)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		for _, event := range page {
			if err := visit(event); err != nil {
				return err
			}
		}
		after = toInt(page[len(page)-1]["id"])
	}
	return nil
}

// ClaimJob takes the execution lease on a queued job. Only one worker can win,
// and a membership downgrade cancels the job instead of starting it.
func (s *Store) ClaimJob(ctx context.Context, jobID, leaseOwner string, leaseSeconds float64) (map[string]any, error) {
	now := s.timestamp()
	expires := s.LeaseExpiry(leaseSeconds)
	var claimed map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE processing_jobs SET status = 'running', lease_owner = ?, lease_expires_at = ?, "+
				"attempt = attempt + 1 - COALESCE((SELECT resume_attempt FROM job_stage_queue WHERE job_id = processing_jobs.id), 0), "+
				"started_at = COALESCE(started_at, ?), updated_at = ?, error = '' "+
				"WHERE id = ? AND status = 'queued' AND membership_cancel_on_requeue = 0 AND "+jobStageReady,
			leaseOwner, expires, now, now, jobID, now)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			pending, err := txRow(ctx, tx,
				"SELECT membership_cancel_on_requeue FROM processing_jobs WHERE id = ? AND status = 'queued'", jobID)
			if err != nil {
				return err
			}
			if pending != nil && toInt(pending["membership_cancel_on_requeue"]) != 0 {
				if _, err := tx.ExecContext(ctx,
					"UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, "+
						"step = '會員權限已變更', lease_owner = '', lease_expires_at = NULL, "+
						"updated_at = ?, finished_at = ? WHERE id = ? AND status = 'queued'",
					now, now, jobID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO job_events(job_id, level, stage, message, created_at) "+
						"VALUES (?, 'warn', '會員權限', '工作尚未開始，因會員權限變更而取消。', ?)",
					jobID, now); err != nil {
					return err
				}
			}
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE job_stage_queue SET resume_attempt = 0 WHERE job_id = ? AND resume_attempt = 1", jobID); err != nil {
			return err
		}
		row, err := txRow(ctx, tx, "SELECT "+jobColumns+" FROM processing_jobs WHERE id = ?", jobID)
		if err != nil {
			return err
		}
		claimed = JobPayload(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// HeartbeatJob extends the lease and reports false once another worker owns it
// or the lease has expired: an expired lease means the reclaimer may already
// have handed the job on, so it must not be renewed from the old worker.
//
// A heartbeat can wait a long time for the database while another job saves. Sent
// before the lease ended, it still counts, and the lease runs from when it arrives.
func (s *Store) HeartbeatJob(ctx context.Context, jobID, leaseOwner string, leaseSeconds float64) (bool, error) {
	sent := s.timestamp()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	result, err := conn.ExecContext(ctx,
		"UPDATE processing_jobs SET lease_expires_at = ?, updated_at = ? "+
			"WHERE id = ? AND status = 'running' AND lease_owner = ? "+
			"AND (lease_expires_at IS NULL OR lease_expires_at >= ?)",
		s.LeaseExpiry(leaseSeconds), s.timestamp(), jobID, leaseOwner, sent)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// UpdateLeasedJob writes progress only while this worker still holds the lease.
// It returns nil when the lease moved on, which callers must treat as fatal.
// The expiry guard closes the window where an expired-but-unreclaimed worker
// would otherwise keep writing over a successor's lease (review 低風險 #9).
func (s *Store) UpdateLeasedJob(ctx context.Context, jobID, leaseOwner string, values map[string]any) (map[string]any, error) {
	allowed := []string{"step", "progress", "checkpoint_json", "result_asset_id"}
	updates := map[string]any{}
	for _, key := range allowed {
		if value, ok := values[key]; ok {
			updates[key] = value
		}
	}
	if len(updates) == 0 {
		return nil, nil
	}
	if step, ok := updates["step"]; ok {
		updates["step"] = truncateRunes(textOf(step), 200)
	}
	if progress, ok := updates["progress"]; ok {
		updates["progress"] = clampProgress(toInt(progress))
	}
	updates["updated_at"] = s.timestamp()
	keys := make([]string, 0, len(updates))
	for key := range updates {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	assignments := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys)+3)
	for _, key := range keys {
		assignments = append(assignments, key+" = ?")
		args = append(args, updates[key])
	}
	args = append(args, jobID, leaseOwner, updates["updated_at"])
	result, err := s.db.ExecContext(ctx,
		"UPDATE processing_jobs SET "+strings.Join(assignments, ", ")+
			" WHERE id = ? AND status = 'running' AND lease_owner = ? "+
			"AND (lease_expires_at IS NULL OR lease_expires_at >= ?)", args...)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return nil, err
	}
	return s.GetJob(ctx, jobID, nil)
}

// SaveJobCheckpoint persists stage results so a restart resumes instead of
// redoing work.
func (s *Store) SaveJobCheckpoint(ctx context.Context, jobID, leaseOwner string, checkpoint map[string]any) (map[string]any, error) {
	if checkpoint == nil {
		checkpoint = map[string]any{}
	}
	return s.UpdateLeasedJob(ctx, jobID, leaseOwner, map[string]any{"checkpoint_json": marshalJSON(checkpoint)})
}

// FinishJob closes a job held under a lease. A stale worker cannot overwrite a
// newer result: the update is conditional on status, lease owner and lease
// expiry (an expired lease may already belong to a successor).
func (s *Store) FinishJob(ctx context.Context, jobID, leaseOwner, status, step, message string) (map[string]any, error) {
	if status != "completed" && status != "failed" && status != "cancelled" {
		return nil, jobRule("工作狀態不正確。")
	}
	now := s.timestamp()
	result, err := s.db.ExecContext(ctx,
		"UPDATE processing_jobs SET status = ?, step = ?, error = ?, lease_owner = '', "+
			"lease_expires_at = NULL, updated_at = ?, finished_at = ? "+
			"WHERE id = ? AND status = 'running' AND lease_owner = ? "+
			"AND (lease_expires_at IS NULL OR lease_expires_at >= ?)",
		status, truncateRunes(step, 200), truncateRunes(message, 2000), now, now, jobID, leaseOwner, now)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return nil, err
	}
	return s.GetJob(ctx, jobID, nil)
}

// ReleaseJob returns a live job to the queue unless a membership change
// cancelled its restart.
func (s *Store) ReleaseJob(ctx context.Context, jobID, leaseOwner, step string) (bool, error) {
	now := s.timestamp()
	released := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		released, err = releaseJobTx(ctx, tx, jobID, leaseOwner, step, now)
		return err
	})
	return released, err
}

func releaseJobTx(ctx context.Context, tx *sql.Tx, jobID, leaseOwner, step, now string) (bool, error) {
	row, err := txRow(ctx, tx, "SELECT membership_cancel_on_requeue FROM processing_jobs "+
		"WHERE id = ? AND status = 'running' AND lease_owner = ?", jobID, leaseOwner)
	if err != nil || row == nil {
		return false, err
	}
	if toInt(row["membership_cancel_on_requeue"]) != 0 {
		if _, err := tx.ExecContext(ctx,
			"UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, "+
				"step = '會員權限已變更', lease_owner = '', lease_expires_at = NULL, "+
				"updated_at = ?, finished_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?",
			now, now, jobID, leaseOwner); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO job_events(job_id, level, stage, message, created_at) "+
			"VALUES (?, 'warn', '會員權限', '工作未完成且尚未完成執行，因會員權限變更而取消。', ?)", jobID, now)
		return err == nil, err
	}
	result, err := tx.ExecContext(ctx, "UPDATE processing_jobs SET status = 'queued', lease_owner = '', "+
		"lease_expires_at = NULL, step = ?, updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?",
		truncateRunes(step, 200), now, jobID, leaseOwner)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// ReclaimExpiredJobs returns abandoned jobs to the queue and reports their ids.
func (s *Store) ReclaimExpiredJobs(ctx context.Context) ([]string, error) {
	now := s.timestamp()
	rows, err := s.getRows(ctx,
		"SELECT id, lease_owner FROM processing_jobs WHERE status = 'running' "+
			"AND (lease_owner = '' OR lease_expires_at IS NULL OR lease_expires_at < ?)", now)
	if err != nil {
		return nil, err
	}
	leases := make([][2]string, 0, len(rows))
	for _, row := range rows {
		leases = append(leases, [2]string{textOf(row["id"]), textOf(row["lease_owner"])})
	}
	return s.requeueJobLeases(ctx, leases, "執行權已失效，工作重新排入佇列。", now)
}

// RunningJobLeases lists the leases currently held, as (job id, owner).
func (s *Store) RunningJobLeases(ctx context.Context) ([][2]string, error) {
	rows, err := s.getRows(ctx, "SELECT id, lease_owner FROM processing_jobs WHERE status = 'running'")
	if err != nil {
		return nil, err
	}
	leases := make([][2]string, 0, len(rows))
	for _, row := range rows {
		leases = append(leases, [2]string{textOf(row["id"]), textOf(row["lease_owner"])})
	}
	return leases, nil
}

// RequeueJobs returns running jobs to the queue, skipping membership-cancelled
// ones. It reports the ids that were actually requeued.
func (s *Store) RequeueJobs(ctx context.Context, jobIDs []string, reason string) ([]string, error) {
	return s.requeueJobs(ctx, jobIDs, reason, nil, "")
}

// RequeueJobLeases only releases claims that still have the observed owner.
func (s *Store) RequeueJobLeases(ctx context.Context, leases [][2]string, reason string) ([]string, error) {
	return s.requeueJobLeases(ctx, leases, reason, "")
}

func (s *Store) requeueJobLeases(ctx context.Context, leases [][2]string, reason, expiredBefore string) ([]string, error) {
	ids := make([]string, 0, len(leases))
	owners := make(map[string]string, len(leases))
	for _, lease := range leases {
		ids = append(ids, lease[0])
		owners[lease[0]] = lease[1]
	}
	return s.requeueJobs(ctx, ids, reason, owners, expiredBefore)
}

func (s *Store) requeueJobs(ctx context.Context, jobIDs []string, reason string, owners map[string]string, expiredBefore string) ([]string, error) {
	seen := map[string]bool{}
	ids := make([]string, 0, len(jobIDs))
	for _, id := range jobIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	now := s.timestamp()
	queued := []string{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
		args := make([]any, 0, len(ids))
		for _, id := range ids {
			args = append(args, id)
		}
		predicate := " WHERE status = 'running' AND id IN (" + placeholders + ")"
		// Serialize the snapshot check with other connections claiming work.
		if _, err := tx.ExecContext(ctx, "UPDATE processing_jobs SET lease_owner = lease_owner"+predicate, args...); err != nil {
			return err
		}
		rows, err := txRows(ctx, tx,
			"SELECT id, lease_owner, lease_expires_at, membership_cancel_on_requeue FROM processing_jobs"+predicate, args...)
		if err != nil {
			return err
		}
		order := map[string]int{}
		for index, id := range ids {
			order[id] = index
		}
		sort.SliceStable(rows, func(left, right int) bool {
			return order[textOf(rows[left]["id"])] < order[textOf(rows[right]["id"])]
		})
		for _, row := range rows {
			jobID := textOf(row["id"])
			owner, expiry := textOf(row["lease_owner"]), textOf(row["lease_expires_at"])
			if owners != nil && owner != owners[jobID] {
				continue
			}
			if expiredBefore != "" && owner != "" && expiry != "" && expiry >= expiredBefore {
				continue
			}
			if toInt(row["membership_cancel_on_requeue"]) != 0 {
				if _, err := tx.ExecContext(ctx,
					"UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, "+
						"step = '會員權限已變更', lease_owner = '', lease_expires_at = NULL, "+
						"updated_at = ?, finished_at = ? WHERE id = ? AND status = 'running'",
					now, now, jobID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO job_events(job_id, level, stage, message, created_at) "+
						"VALUES (?, 'warn', '會員權限', '工作未完成且尚未完成執行，因會員權限變更而取消。', ?)",
					jobID, now); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE processing_jobs SET status = 'queued', lease_owner = '', lease_expires_at = NULL, "+
					"step = COALESCE((SELECT CASE stage WHEN 'transcribe' THEN '等待轉錄' ELSE '等待 AI 校正' END "+
					"FROM job_stage_queue WHERE job_id = processing_jobs.id), '等待接續處理'), "+
					"updated_at = ? WHERE id = ? AND status = 'running'",
				now, jobID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO job_events(job_id, level, stage, message, created_at) "+
					"VALUES (?, 'warn', '等待接續處理', ?, ?)", jobID, reason, now); err != nil {
				return err
			}
			queued = append(queued, jobID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return queued, nil
}

// QueuedJobIDs lists queued jobs in creation order.
func (s *Store) QueuedJobIDs(ctx context.Context) ([]string, error) {
	return s.queuedJobIDs(ctx, "")
}

func (s *Store) queuedJobIDs(ctx context.Context, predicate string, args ...any) ([]string, error) {
	rows, err := s.getRows(ctx, "SELECT id FROM processing_jobs WHERE status = 'queued'"+predicate+" ORDER BY created_at, "+db.Ordinal(s.db), args...)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, textOf(row["id"]))
	}
	return ids, nil
}

// JobCancelRequested reports the cancel flag, which workers poll between stages.
func (s *Store) JobCancelRequested(ctx context.Context, jobID string) (bool, error) {
	row, err := s.getRow(ctx, "SELECT cancel_requested FROM processing_jobs WHERE id = ?", jobID)
	if err != nil || row == nil {
		return false, err
	}
	return toInt(row["cancel_requested"]) != 0, nil
}

// RequestJobCancel asks a job to stop: queued jobs stop at once, running jobs
// stop at their next checkpoint.
func (s *Store) RequestJobCancel(ctx context.Context, jobID string, owner *string) (map[string]any, error) {
	now := s.timestamp()
	var payload map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		statement := "SELECT " + jobColumns + " FROM processing_jobs WHERE id = ?"
		args := []any{jobID}
		if owner != nil {
			statement += " AND owner = ?"
			args = append(args, *owner)
		}
		row, err := txRow(ctx, tx, statement, args...)
		if err != nil || row == nil {
			if row == nil {
				payload = nil
			}
			return err
		}
		status := textOf(row["status"])
		var message string
		switch status {
		case "queued":
			if _, err := tx.ExecContext(ctx,
				"UPDATE processing_jobs SET status = 'cancelled', cancel_requested = 1, step = '已取消', "+
					"lease_owner = '', lease_expires_at = NULL, updated_at = ?, finished_at = ? WHERE id = ?",
				now, now, jobID); err != nil {
				return err
			}
			message = "工作已取消。"
		case "running":
			if _, err := tx.ExecContext(ctx,
				"UPDATE processing_jobs SET cancel_requested = 1, step = '正在取消', updated_at = ? WHERE id = ?",
				now, jobID); err != nil {
				return err
			}
			message = "已收到取消要求，將在下一個檢查點停止。"
		default:
			payload = JobPayload(row)
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO job_events(job_id, level, stage, message, created_at) VALUES (?, 'info', '', ?, ?)",
			jobID, message, now); err != nil {
			return err
		}
		updated, err := txRow(ctx, tx, "SELECT "+jobColumns+" FROM processing_jobs WHERE id = ?", jobID)
		if err != nil {
			return err
		}
		payload = JobPayload(updated)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// RetryJob queues a fresh attempt that reuses the original inputs of a finished
// job, keeping the checkpoint so completed stages are not redone.
func (s *Store) RetryJob(ctx context.Context, jobID string, owner *string) (map[string]any, error) {
	statement := "SELECT " + jobColumns + " FROM processing_jobs WHERE id = ?"
	args := []any{jobID}
	if owner != nil {
		statement += " AND owner = ?"
		args = append(args, *owner)
	}
	row, err := s.getRow(ctx, statement, args...)
	if err != nil || row == nil {
		return nil, err
	}
	status := textOf(row["status"])
	if status != "failed" && status != "cancelled" {
		return nil, jobRule("只有失敗或已取消的工作可以重試。")
	}
	active, err := s.getRow(ctx,
		"SELECT 1 AS present FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')",
		textOf(row["video_id"]))
	if err != nil {
		return nil, err
	}
	if active != nil {
		return nil, jobRule("這部影片已在處理中。")
	}
	params := decodeJSONObject(row["params_json"])
	checkpoint := decodeJSONObject(row["checkpoint_json"])
	delete(checkpoint, AutomaticStageResumesKey)
	job, err := s.CreateJob(ctx, JobOptions{
		VideoID:       textOf(row["video_id"]),
		Language:      textOf(row["language"]),
		AutoProcess:   toInt(row["auto_process"]) != 0,
		Owner:         owner,
		Kind:          textOf(row["kind"]),
		Params:        params,
		Glossary:      decodeJSONArray(row["glossary_json"]),
		InputRevision: ptrInt(toInt(row["input_revision"])),
		Attempt:       0,
		Checkpoint:    checkpoint,
	})
	if err != nil || job == nil {
		return nil, err
	}
	if _, err := s.AddJobEvent(ctx, textOf(job["id"]),
		fmt.Sprintf("由工作 %s 重試，沿用原輸入與已完成階段。", jobID), "info", "等待處理", MaxJobEventBytes); err != nil {
		return nil, err
	}
	return job, nil
}

func ptrInt(value int64) *int64 { return &value }

func clampProgress(value int64) int64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func containsString(list []string, needle string) bool {
	for _, item := range list {
		if item == needle {
			return true
		}
	}
	return false
}

// truncateBytes cuts on a UTF-8 boundary, like Python's "decode(..., 'ignore')".
func truncateBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// ErrJobGone reports a job that no longer exists; callers treat it like
// ErrNotFound at the HTTP boundary.
var ErrJobGone = errors.New("job not found")
