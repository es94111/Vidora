package store

import (
	"context"
	"database/sql"
	"errors"
)

const (
	ReadingSpeechCandidate = "candidate"
	ReadingSpeechActive    = "active"
	ReadingSpeechStale     = "stale"
)

var (
	ErrReadingSpeechChanged = errors.New("reading speech version changed")
	ErrReadingSpeechConfirm = errors.New("reading speech replacement needs confirmation")
)

type ReadingSpeechDocument struct {
	Owner, VideoID, Kind string
}

type ReadingSpeechSettings struct {
	Language, Revision, Provider, Model, Voice, VoiceLabel, Digest string
	SplitterVersion, FormatVersion                                 int
}

func (s ReadingSpeechSettings) Matches(other ReadingSpeechSettings) bool {
	s.VoiceLabel, other.VoiceLabel = "", ""
	return s == other
}

type ReadingSpeechGeneration struct {
	ReadingSpeechDocument
	ReadingSpeechSettings
	ID, RequestID, State, CreatedAt, CompletedAt string
	Total, Ready, Working                        int
	Problem, ProblemEventID                      string
	NeedsNewAttempt, FirstReady                  bool
}

type ReadingSpeechSelection struct {
	Active, Candidate *ReadingSpeechGeneration
}

const speechGenerationColumns = `g.id, g.owner, g.video_id, g.kind, g.language, g.revision,
	g.provider, g.model, g.voice, g.voice_label, g.settings_digest, g.splitter_version, g.format_version,
	g.request_id, g.state, g.created_at, g.completed_at, g.part_count,
	(SELECT COUNT(*) FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.state='ready'),
	(SELECT COUNT(*) FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.requested=1 AND p.state IN ('waiting','working')),
	COALESCE((SELECT p.error_code FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.state='failed'
		ORDER BY p.part LIMIT 1), ''),
	COALESCE((SELECT p.event_id FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.state='failed'
		ORDER BY p.part LIMIT 1), ''),
	EXISTS(SELECT 1 FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.part=0 AND p.state='ready'),
	EXISTS(SELECT 1 FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.state='failed' AND p.needs_new_attempt=1)`

func scanReadingSpeechGeneration(row rowScanner) (*ReadingSpeechGeneration, error) {
	g := &ReadingSpeechGeneration{}
	err := row.Scan(&g.ID, &g.Owner, &g.VideoID, &g.Kind, &g.Language, &g.Revision,
		&g.Provider, &g.Model, &g.Voice, &g.VoiceLabel, &g.Digest, &g.SplitterVersion, &g.FormatVersion,
		&g.RequestID, &g.State, &g.CreatedAt, &g.CompletedAt, &g.Total, &g.Ready, &g.Working, &g.Problem, &g.ProblemEventID, &g.FirstReady, &g.NeedsNewAttempt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return g, err
}

type speechQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readingSpeechLookup(ctx context.Context, queryer speechQueryer, key ReadingSpeechDocument) (ReadingSpeechSelection, error) {
	var selected ReadingSpeechSelection
	rows, err := queryer.QueryContext(ctx, `SELECT `+speechGenerationColumns+`
		FROM reading_speech_generations g WHERE g.owner=? AND g.video_id=? AND g.kind=? AND g.state<>'retired'`,
		key.Owner, key.VideoID, key.Kind)
	if err != nil {
		return selected, err
	}
	defer rows.Close()
	for rows.Next() {
		generation, err := scanReadingSpeechGeneration(rows)
		if err != nil {
			return selected, err
		}
		if generation.State == ReadingSpeechActive {
			selected.Active = generation
		} else {
			selected.Candidate = generation
		}
	}
	return selected, rows.Err()
}

func (s *Store) ReadingSpeechLookup(ctx context.Context, key ReadingSpeechDocument) (ReadingSpeechSelection, error) {
	return readingSpeechLookup(ctx, s.db, key)
}

func (s *Store) ReadingSpeechGeneration(ctx context.Context, owner, videoID, id string) (*ReadingSpeechGeneration, error) {
	return scanReadingSpeechGeneration(s.db.QueryRowContext(ctx, `SELECT `+speechGenerationColumns+`
		FROM reading_speech_generations g WHERE g.owner=? AND g.video_id=? AND g.id=? AND g.state<>'retired'`,
		owner, videoID, id))
}

// Lock the document before changing which versions can serve it. An upsert
// takes the row lock on PostgreSQL and the write lock on SQLCipher.
func lockReadingSpeechDocument(ctx context.Context, tx *sql.Tx, key ReadingSpeechDocument) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO reading_speech_documents(owner, video_id, kind)
		SELECT owner, id, ? FROM videos WHERE id=? AND owner=?
		ON CONFLICT(owner, video_id, kind) DO UPDATE SET kind=excluded.kind`,
		key.Kind, key.VideoID, key.Owner)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if count == 0 && err == nil {
		return ErrNotFound
	}
	return err
}

type StartReadingSpeech struct {
	Document        ReadingSpeechDocument
	Settings        ReadingSpeechSettings
	RequestID       string
	Total           int
	Part            int     // -1 requests the complete document.
	Replace         *string // If set, the previously displayed active ID (or "").
	PlaybackKey     string
	RestartPlayback bool
}

func (s *Store) StartReadingSpeech(ctx context.Context, start StartReadingSpeech) (generation *ReadingSpeechGeneration, err error) {
	if start.Total < 1 || start.Part < -1 || start.Part >= start.Total {
		return nil, ErrReadingSpeechChanged
	}
	key := start.Document
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := lockReadingSpeechDocument(ctx, tx, key); err != nil {
			return err
		}
		bind := func(g *ReadingSpeechGeneration) error {
			if start.PlaybackKey == "" {
				return nil
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO reading_speech_playbacks(owner,video_id,kind,playback_key,generation_id,touched_at)
				VALUES (?,?,?,?,?,?) ON CONFLICT(owner,video_id,kind,playback_key) DO UPDATE SET
				generation_id=excluded.generation_id,touched_at=excluded.touched_at`,
				key.Owner, key.VideoID, key.Kind, start.PlaybackKey, g.ID, s.now().UnixMilli())
			return err
		}
		if start.PlaybackKey != "" && !start.RestartPlayback {
			pinned, err := scanReadingSpeechGeneration(tx.QueryRowContext(ctx, `SELECT `+speechGenerationColumns+`
				FROM reading_speech_playbacks b JOIN reading_speech_generations g ON g.id=b.generation_id
				WHERE b.owner=? AND b.video_id=? AND b.kind=? AND b.playback_key=?`,
				key.Owner, key.VideoID, key.Kind, start.PlaybackKey))
			if err != nil {
				return err
			}
			if pinned != nil {
				if pinned.State != ReadingSpeechActive && pinned.State != ReadingSpeechCandidate ||
					!pinned.ReadingSpeechSettings.Matches(start.Settings) {
					return ErrReadingSpeechChanged
				}
				generation = pinned
				if _, err := tx.ExecContext(ctx, `UPDATE reading_speech_parts SET requested=1
					WHERE generation_id=? AND part=?`, pinned.ID, start.Part); err != nil {
					return err
				}
				return bind(generation)
			}
			if start.Part > 0 {
				return ErrReadingSpeechChanged
			}

		}

		existing, err := readingSpeechLookup(ctx, tx, key)
		if err != nil {
			return err
		}
		if start.Replace == nil && existing.Active != nil && start.Settings.Matches(existing.Active.ReadingSpeechSettings) {
			generation = existing.Active
			return bind(generation)
		}
		candidate := existing.Candidate
		if start.Replace == nil && (existing.Active != nil ||
			(candidate != nil && (candidate.State == ReadingSpeechStale ||
				!start.Settings.Matches(candidate.ReadingSpeechSettings)))) {
			return ErrReadingSpeechConfirm
		}
		if start.Replace != nil {
			activeID := ""
			if existing.Active != nil {
				activeID = existing.Active.ID
				if existing.Active.RequestID == start.RequestID {
					generation = existing.Active
					return nil
				}
			}
			if activeID == "" && candidate != nil {
				activeID = candidate.ID
			}
			if activeID != *start.Replace && (candidate == nil || candidate.RequestID != start.RequestID) {
				return ErrReadingSpeechChanged
			}
		}
		if candidate := existing.Candidate; candidate != nil && candidate.State == ReadingSpeechCandidate &&
			start.Settings.Matches(candidate.ReadingSpeechSettings) {
			generation = candidate
			// Idempotent starts can request more parts, never restart failures.
			_, err = tx.ExecContext(ctx, `UPDATE reading_speech_parts SET requested=1
				WHERE generation_id=? AND (? < 0 OR part=?)`, candidate.ID, start.Part, start.Part)
			if err != nil {
				return err
			}
			return bind(generation)
		}
		var previouslyStarted bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM reading_speech_generations
			WHERE owner=? AND video_id=? AND kind=? AND request_id=?)`, key.Owner, key.VideoID, key.Kind, start.RequestID).Scan(&previouslyStarted)
		if err != nil {
			return err
		}
		if previouslyStarted {
			return ErrReadingSpeechChanged
		}
		if candidate := existing.Candidate; candidate != nil {
			// A request from an older client for one part should not cancel
			// another browser's explicitly started document.
			if start.Part >= 0 && candidate.State == ReadingSpeechCandidate && candidate.Revision == start.Settings.Revision && candidate.Working > 0 {
				return ErrReadingSpeechChanged
			}
			if _, err := tx.ExecContext(ctx, `UPDATE reading_speech_generations SET state='retired', retired_at=? WHERE id=?`,
				s.now().UnixMilli(), candidate.ID); err != nil {
				return err
			}
		}
		generation = &ReadingSpeechGeneration{ReadingSpeechDocument: key, ReadingSpeechSettings: start.Settings,
			ID: NewUUID(), RequestID: start.RequestID, State: ReadingSpeechCandidate,
			CreatedAt: s.timestamp(), Total: start.Total}
		g := generation
		if _, err := tx.ExecContext(ctx, `INSERT INTO reading_speech_generations
			(id, owner, video_id, kind, language, revision, provider, model, voice, voice_label,
			 settings_digest, splitter_version, format_version, request_id, part_count, state, created_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'candidate',?)`,
			g.ID, key.Owner, key.VideoID, key.Kind, g.Language, g.Revision, g.Provider, g.Model, g.Voice, g.VoiceLabel,
			g.Digest, g.SplitterVersion, g.FormatVersion, g.RequestID, g.Total, g.CreatedAt); err != nil {
			return err
		}
		insert, err := tx.PrepareContext(ctx, `INSERT INTO reading_speech_parts(generation_id, part, state, requested, request_id)
			VALUES (?,?,'waiting',?,?)`)
		if err != nil {
			return err
		}
		defer insert.Close()
		for part := 0; part < g.Total; part++ {
			requested := start.Part < 0 || start.Part == part
			if _, err := insert.ExecContext(ctx, g.ID, part, boolInt(requested), g.RequestID); err != nil {
				return err
			}
			if requested {
				g.Working++
			}
		}
		return bind(generation)
	})
	return generation, err
}

func (s *Store) RetryReadingSpeech(ctx context.Context, generation *ReadingSpeechGeneration, requestID string, confirmed bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := lockReadingSpeechDocument(ctx, tx, generation.ReadingSpeechDocument); err != nil {
			return err
		}
		var needsNew bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM reading_speech_parts
			WHERE generation_id=? AND state='failed' AND needs_new_attempt=1)`, generation.ID).Scan(&needsNew); err != nil {
			return err
		}
		if needsNew && !confirmed {
			return ErrReadingSpeechChanged
		}
		action, err := tx.ExecContext(ctx, `INSERT INTO reading_speech_actions(generation_id, request_id)
			SELECT id, ? FROM reading_speech_generations WHERE id=? AND state IN ('candidate','active')
			ON CONFLICT(generation_id, request_id) DO NOTHING`, requestID, generation.ID)
		if err != nil {
			return err
		}
		if count, err := action.RowsAffected(); err != nil || count == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE reading_speech_parts SET
			state='waiting', requested=1, lease_token='', lease_until=0,
			attempt_id=CASE WHEN needs_new_attempt=1 THEN '' ELSE attempt_id END,
			request_id=CASE WHEN needs_new_attempt=1 THEN ? ELSE request_id END,
			error_code='', event_id='', upstream_status=0, needs_new_attempt=0
			WHERE generation_id=? AND state='failed' AND (needs_new_attempt=0 OR ?=1)
			AND EXISTS (SELECT 1 FROM reading_speech_generations g WHERE g.id=generation_id AND g.state IN ('candidate','active'))`,
			requestID, generation.ID, boolInt(confirmed))
		if err != nil {
			return err
		}
		// Legacy clients can leave a partially saved document. An explicit
		// web continuation requests the remaining waiting parts as well.
		_, err = tx.ExecContext(ctx, `UPDATE reading_speech_parts SET requested=1
			WHERE generation_id=? AND state='waiting'`, generation.ID)
		return err
	})
}

// Retirement takes a generation out of every read and claim immediately.
// The separate attempt index remains available even after a video cascades.
func (s *Store) ClearReadingSpeech(ctx context.Context, owner, videoID, kind string) error {
	return s.RetireReadingSpeech(ctx, s.db, owner, videoID, kind)
}

type readingSpeechExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// RetireReadingSpeech can participate in an administrative audit transaction.
func (s *Store) RetireReadingSpeech(ctx context.Context, executor readingSpeechExecer, owner, videoID, kind string) error {
	_, err := executor.ExecContext(ctx, `UPDATE reading_speech_generations SET state='retired', retired_at=?
		WHERE owner=? AND (?='' OR video_id=?) AND (?='' OR kind=?) AND state<>'retired'`,
		s.now().UnixMilli(), owner, videoID, videoID, kind, kind)
	return err
}

func (s *Store) ReadingSpeechAccountBlocked(ctx context.Context, owner string) (bool, error) {
	var blocked bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM admin_users
		WHERE email=? AND (enabled=0 OR membership_role='guest'))`, owner).Scan(&blocked)
	return blocked, err
}
