package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/es94111/vidora/internal/db"
)

const (
	AskPromptDevelopment     = "development"
	AskPromptHoldout         = "holdout"
	AskPromptDevCases        = 12
	AskPromptHoldoutCases    = 8
	AskPromptDevRequests     = 28
	AskPromptHoldoutRequests = 18
)

var ErrAskPromptConflict = errors.New("Ask AI 提示詞版本或評估狀態已變更，請重新整理。")

type AskPromptVersion struct {
	ID        string `json:"id"`
	Guidance  string `json:"guidance"`
	Actor     string `json:"actor,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type AskPromptActive struct {
	Revision int64 `json:"revision"`
	AskPromptVersion
}

type AskPromptScore struct {
	Grounding  bool   `json:"grounding"`
	Timestamps bool   `json:"timestamps"`
	FollowUp   bool   `json:"follow_up"`
	Formula    bool   `json:"formula"`
	Reason     string `json:"reason"`
}

type AskPromptEvaluation struct {
	Answer       string          `json:"answer"`
	Usable       bool            `json:"usable"`
	FormatOK     bool            `json:"format_ok"`
	TimeFormatOK bool            `json:"time_format_ok"`
	Score        *AskPromptScore `json:"score,omitempty"`
	Override     *AskPromptScore `json:"override,omitempty"`
}

func (e AskPromptEvaluation) effectiveScore() *AskPromptScore {
	if e.Override != nil {
		return e.Override
	}
	return e.Score
}

type AskPromptPair struct {
	CaseID    string              `json:"case_id"`
	Baseline  AskPromptEvaluation `json:"baseline"`
	Candidate AskPromptEvaluation `json:"candidate"`
}

type AskPromptRound struct {
	ID                  string          `json:"id"`
	Actor               string          `json:"actor"`
	BaselineRevision    int64           `json:"baseline_revision"`
	BaselineGuidance    string          `json:"baseline_guidance"`
	ProviderFingerprint string          `json:"-"`
	Model               string          `json:"model"`
	Dataset             string          `json:"dataset"`
	ParentID            string          `json:"parent_id,omitempty"`
	Focus               string          `json:"focus,omitempty"`
	Phase               string          `json:"phase"`
	Status              string          `json:"status"`
	Candidate           string          `json:"candidate"`
	CandidateSummary    string          `json:"candidate_summary"`
	Development         []AskPromptPair `json:"development,omitempty"`
	Holdout             []AskPromptPair `json:"holdout,omitempty"`
	ReportRevision      string          `json:"report_revision,omitempty"`
	Requests            int             `json:"requests"`
	LeaseID             string          `json:"-"`
	Error               string          `json:"error,omitempty"`
	CreatedAt           string          `json:"created_at"`
	UpdatedAt           string          `json:"updated_at"`
}

func (r AskPromptRound) CanApply() bool {
	if r.Phase != AskPromptHoldout || r.Status != "ready" || r.Candidate == "" || len(r.Holdout) != AskPromptHoldoutCases {
		return false
	}
	improved := false
	for _, pair := range r.Holdout {
		b, c := pair.Baseline.effectiveScore(), pair.Candidate.effectiveScore()
		if b == nil || c == nil || !pair.Candidate.Usable || !pair.Candidate.FormatOK || !pair.Candidate.TimeFormatOK ||
			(b.Grounding && !c.Grounding) || (b.Timestamps && !c.Timestamps) ||
			(b.FollowUp && !c.FollowUp) || (b.Formula && !c.Formula) {
			return false
		}
		improved = improved || (!b.Grounding && c.Grounding) || (!b.Timestamps && c.Timestamps)
	}
	return improved
}

type askPromptQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readAskPromptActive(ctx context.Context, db askPromptQueryer) (AskPromptActive, error) {
	var a AskPromptActive
	err := db.QueryRowContext(ctx, `SELECT a.revision,COALESCE(v.id,''),COALESCE(v.guidance,''),
		COALESCE(v.actor,''),COALESCE(v.created_at,'') FROM ask_prompt_active a
		LEFT JOIN ask_prompt_versions v ON v.id=a.version_id WHERE a.id=1`).
		Scan(&a.Revision, &a.ID, &a.Guidance, &a.Actor, &a.CreatedAt)
	return a, err
}

func (s *Store) AskPromptActive(ctx context.Context) (AskPromptActive, error) {
	return readAskPromptActive(ctx, s.DB())
}

func (s *Store) AskPromptVersions(ctx context.Context) ([]AskPromptVersion, error) {
	rows, err := s.DB().QueryContext(ctx, "SELECT id,guidance,actor,created_at FROM ask_prompt_versions ORDER BY created_at DESC,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []AskPromptVersion{}
	for rows.Next() {
		var version AskPromptVersion
		if err := rows.Scan(&version.ID, &version.Guidance, &version.Actor, &version.CreatedAt); err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func readAskPromptRound(ctx context.Context, db askPromptQueryer, id string) (AskPromptRound, error) {
	var r AskPromptRound
	var development, holdout []byte
	err := db.QueryRowContext(ctx, `SELECT id,actor,baseline_revision,baseline_guidance,provider_fingerprint,
		model,dataset,parent_id,focus,phase,status,candidate,candidate_summary,development_json,holdout_json,
		requests,lease_id,error,created_at,updated_at FROM ask_prompt_rounds WHERE id=?`, id).
		Scan(&r.ID, &r.Actor, &r.BaselineRevision, &r.BaselineGuidance, &r.ProviderFingerprint, &r.Model, &r.Dataset,
			&r.ParentID, &r.Focus, &r.Phase, &r.Status, &r.Candidate, &r.CandidateSummary, &development, &holdout,
			&r.Requests, &r.LeaseID, &r.Error, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(development, &r.Development); err != nil {
		return r, err
	}
	if r.Phase == AskPromptHoldout && r.Status == "ready" {
		revision := sha256.Sum256(holdout)
		r.ReportRevision = hex.EncodeToString(revision[:])
	}
	return r, json.Unmarshal(holdout, &r.Holdout)
}

func (s *Store) AskPromptRound(ctx context.Context, id string) (AskPromptRound, error) {
	return readAskPromptRound(ctx, s.DB(), id)
}

type AskPromptRoundSummary struct {
	ID        string `json:"id"`
	Model     string `json:"model"`
	Phase     string `json:"phase"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	Votes     int    `json:"votes"`
}

func (s *Store) AskPromptRounds(ctx context.Context, reviewer, dataset string) ([]AskPromptRoundSummary, error) {
	var rows *sql.Rows
	var err error
	if reviewer == "" {
		rows, err = s.DB().QueryContext(ctx, "SELECT id,model,phase,status,created_at,0 FROM ask_prompt_rounds ORDER BY created_at DESC,id DESC LIMIT 50")
	} else {
		rows, err = s.DB().QueryContext(ctx, `SELECT r.id,r.model,r.phase,r.status,r.created_at,
			(SELECT COUNT(*) FROM ask_prompt_votes v WHERE v.round_id=r.id AND v.email=i.email)
			FROM ask_prompt_reviewers i JOIN ask_prompt_rounds r ON r.id=i.round_id
			JOIN admin_users u ON u.email=i.email AND u.enabled=1
			WHERE i.email=? AND r.dataset=? AND i.revoked_at='' AND r.phase='development' AND r.status='ready'
			ORDER BY r.created_at DESC,r.id DESC`, reviewer, dataset)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AskPromptRoundSummary{}
	for rows.Next() {
		var item AskPromptRoundSummary
		if err := rows.Scan(&item.ID, &item.Model, &item.Phase, &item.Status, &item.CreatedAt, &item.Votes); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func askPromptChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrAskPromptConflict
	}
	return err
}

func (s *Store) QueueAskPromptRound(ctx context.Context, r AskPromptRound) error {
	// The unique index serializes enqueues across processes and deployment roles.
	return askPromptChanged(s.DB().ExecContext(ctx, `INSERT INTO ask_prompt_rounds
		(id,actor,baseline_revision,baseline_guidance,provider_fingerprint,model,dataset,parent_id,focus,created_at,updated_at)
		SELECT ?,?,revision,COALESCE(v.guidance,''),?,?,?,?,?,?,? FROM ask_prompt_active a
		LEFT JOIN ask_prompt_versions v ON v.id=a.version_id WHERE a.id=1 AND a.revision=? ON CONFLICT DO NOTHING`,
		r.ID, r.Actor, r.ProviderFingerprint, r.Model, r.Dataset, r.ParentID, r.Focus, Now(), Now(), r.BaselineRevision))
}

func (s *Store) QueueAskPromptHoldout(ctx context.Context, id, actor, fingerprint, dataset string) error {
	result, err := s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET
		phase='holdout',status='queued',actor=?,requests=0,error='',updated_at=?
		WHERE id=? AND candidate<>'' AND provider_fingerprint=? AND dataset=?
		AND ((phase='development' AND status='ready')
			OR (phase='holdout' AND status IN ('failed','cancelled') AND requests=0))
		AND baseline_revision=(SELECT revision FROM ask_prompt_active WHERE id=1)`, actor, Now(), id, fingerprint, dataset)
	if db.IsUniqueViolation(err) {
		return ErrAskPromptConflict
	}
	return askPromptChanged(result, err)
}

func (s *Store) CancelAskPromptRound(ctx context.Context, id string) error {
	return askPromptChanged(s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET
		status=CASE WHEN status='ready' THEN 'closed' WHEN status='queued' THEN 'cancelled' ELSE status END,
		error=CASE WHEN status='running' THEN '已停止評估。' ELSE error END,updated_at=?
		WHERE id=? AND status IN ('queued','running','ready')`, Now(), id))
}

const askPromptLease = 90 * time.Second

// ClaimAskPromptRound interrupts expired executions before claiming fresh work.
// A request may already have reached the provider when a process dies.
func (s *Store) ClaimAskPromptRound(ctx context.Context) (AskPromptRound, error) {
	now := time.Now()
	if _, err := s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET
		status='failed',error='評估已中斷，已保留完成的結果。',lease_id='',lease_until='',updated_at=?
		WHERE status='running' AND lease_until<=?`, FormatTimestamp(now), FormatTimestamp(now)); err != nil {
		return AskPromptRound{}, err
	}
	leaseID := NewUUID()
	result, err := s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET status='running',lease_id=?,lease_until=?,updated_at=?
		WHERE id=(SELECT id FROM ask_prompt_rounds WHERE status='queued' LIMIT 1) AND status='queued'`,
		leaseID, FormatTimestamp(now.Add(askPromptLease)), FormatTimestamp(now))
	if err != nil {
		return AskPromptRound{}, err
	}
	claimed, err := result.RowsAffected()
	if err != nil {
		return AskPromptRound{}, err
	}
	if claimed == 0 {
		return AskPromptRound{}, ErrNotFound
	}
	var id string
	if err := s.DB().QueryRowContext(ctx, "SELECT id FROM ask_prompt_rounds WHERE lease_id=?", leaseID).Scan(&id); err != nil {
		return AskPromptRound{}, err
	}
	return s.AskPromptRound(ctx, id)
}

func (s *Store) HeartbeatAskPromptRound(ctx context.Context, r AskPromptRound) error {
	now := time.Now()
	return askPromptChanged(s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET lease_until=?
		WHERE id=? AND status='running' AND lease_id=? AND lease_until>? AND error=''`,
		FormatTimestamp(now.Add(askPromptLease)), r.ID, r.LeaseID, FormatTimestamp(now)))
}

func (s *Store) ReserveAskPromptRequest(ctx context.Context, r AskPromptRound) error {
	limit := AskPromptDevRequests
	if r.Phase == AskPromptHoldout {
		limit = AskPromptHoldoutRequests
	}
	return askPromptChanged(s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET requests=requests+1,updated_at=?
		WHERE id=? AND status='running' AND lease_id=? AND lease_until>? AND error='' AND requests<?`,
		Now(), r.ID, r.LeaseID, Now(), limit))
}

func (s *Store) CheckpointAskPromptRound(ctx context.Context, r AskPromptRound) error {
	development, err := json.Marshal(r.Development)
	if err != nil {
		return err
	}
	holdout, err := json.Marshal(r.Holdout)
	if err != nil {
		return err
	}
	return askPromptChanged(s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET
		candidate=?,candidate_summary=?,development_json=?,holdout_json=?,updated_at=?
		WHERE id=? AND status='running' AND lease_id=? AND lease_until>? AND error=''`,
		r.Candidate, r.CandidateSummary, string(development), string(holdout), Now(), r.ID, r.LeaseID, Now()))
}

func (s *Store) FinishAskPromptRound(ctx context.Context, r AskPromptRound, status, message string) error {
	return askPromptChanged(s.DB().ExecContext(ctx, `UPDATE ask_prompt_rounds SET
		status=CASE WHEN error<>'' THEN 'cancelled' ELSE ? END,
		error=CASE WHEN error<>'' THEN error ELSE ? END,lease_id='',lease_until='',updated_at=?
		WHERE id=? AND status='running' AND lease_id=?`, status, message, Now(), r.ID, r.LeaseID))
}

type AskPromptAudit func(*sql.Tx, string, string) error

func (s *Store) OverrideAskPromptScore(ctx context.Context, id, caseID, side string, score AskPromptScore, audit AskPromptAudit) error {
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		r, err := readAskPromptRound(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Phase != AskPromptHoldout || r.Status != "ready" {
			return ErrAskPromptConflict
		}
		for i := range r.Holdout {
			pair := &r.Holdout[i]
			if pair.CaseID != caseID {
				continue
			}
			if side == "baseline" {
				pair.Baseline.Override = &score
			} else {
				pair.Candidate.Override = &score
			}
			report, err := json.Marshal(r.Holdout)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE ask_prompt_rounds SET holdout_json=?,updated_at=? WHERE id=?", string(report), Now(), id); err != nil {
				return err
			}
			return audit(tx, "ask_prompt.review", id+"/"+caseID+"/"+side)
		}
		return ErrNotFound
	})
}

type AskPromptApplyGuard struct {
	Dataset             string
	ReportRevision      string
	ProviderFingerprint func(*sql.Tx) (string, error)
}

func (s *Store) ActivateAskPrompt(ctx context.Context, expected int64, id, actor string, guard *AskPromptApplyGuard, audit AskPromptAudit) error {
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		active, err := readAskPromptActive(ctx, tx)
		if err != nil {
			return err
		}
		if active.Revision != expected || active.ID == id {
			return ErrAskPromptConflict
		}
		action := "ask_prompt.rollback"
		if guard != nil {
			r, err := readAskPromptRound(ctx, tx, id)
			if err != nil {
				return err
			}
			if r.BaselineRevision != expected || r.Dataset != guard.Dataset || r.ReportRevision != guard.ReportRevision || !r.CanApply() {
				return ErrAskPromptConflict
			}
			fingerprint, err := guard.ProviderFingerprint(tx)
			if err != nil || r.ProviderFingerprint != fingerprint {
				return ErrAskPromptConflict
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO ask_prompt_versions(id,guidance,actor,created_at) VALUES (?,?,?,?)", id, r.Candidate, actor, Now()); err != nil {
				return err
			}
			action = "ask_prompt.apply"
		} else if id != "" {
			var exists int
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ask_prompt_versions WHERE id=?)", id).Scan(&exists); err != nil {
				return err
			}
			if exists == 0 {
				return ErrNotFound
			}
		}
		if err := askPromptChanged(tx.ExecContext(ctx, "UPDATE ask_prompt_active SET version_id=NULLIF(?,''),revision=revision+1 WHERE id=1 AND revision=?", id, expected)); err != nil {
			return err
		}
		target := id
		if target == "" {
			target = "builtin"
		}
		return audit(tx, action, target)
	})
}

type AskPromptReviewer struct {
	Email     string `json:"email"`
	RevokedAt string `json:"revoked_at,omitempty"`
}
type AskPromptVote struct {
	Email  string `json:"email,omitempty"`
	CaseID string `json:"case_id"`
	Choice string `json:"choice"`
	Reason string `json:"reason"`
}

func (s *Store) SetAskPromptReviewers(ctx context.Context, id string, emails []string, audit AskPromptAudit) error {
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		r, err := readAskPromptRound(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Phase != AskPromptDevelopment || r.Status != "ready" {
			return ErrAskPromptConflict
		}
		if _, err = tx.ExecContext(ctx, "UPDATE ask_prompt_reviewers SET revoked_at=? WHERE round_id=? AND revoked_at=''", Now(), id); err != nil {
			return err
		}
		for _, email := range emails {
			err := askPromptChanged(tx.ExecContext(ctx, `INSERT INTO ask_prompt_reviewers(round_id,email,blind_seed)
				SELECT ?,email,? FROM admin_users WHERE email=? AND enabled=1
				ON CONFLICT(round_id,email) DO UPDATE SET revoked_at=''`, id, NewUUID(), email))
			if err != nil {
				return err
			}
		}
		return audit(tx, "ask_prompt.reviewers", id)
	})
}

func readAskPromptInvitation(ctx context.Context, db askPromptQueryer, id, email string) (string, error) {
	var seed string
	err := db.QueryRowContext(ctx, `SELECT i.blind_seed FROM ask_prompt_reviewers i
		JOIN ask_prompt_rounds r ON r.id=i.round_id JOIN admin_users u ON u.email=i.email AND u.enabled=1
		WHERE i.round_id=? AND i.email=? AND i.revoked_at='' AND r.phase='development' AND r.status='ready'`, id, email).Scan(&seed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return seed, err
}

func (s *Store) AskPromptInvitation(ctx context.Context, id, email string) (AskPromptRound, string, error) {
	seed, err := readAskPromptInvitation(ctx, s.DB(), id, email)
	if err != nil {
		return AskPromptRound{}, "", err
	}
	round, err := s.AskPromptRound(ctx, id)
	if err == nil && (round.Phase != AskPromptDevelopment || round.Status != "ready") {
		err = ErrNotFound
	}
	return round, seed, err
}

func AskPromptBaselineFirst(seed, caseID string) bool {
	return sha256.Sum256([]byte(seed + "\n" + caseID))[0]&1 == 0
}

func (s *Store) SaveAskPromptVote(ctx context.Context, id, email, dataset string, vote AskPromptVote) error {
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		seed, err := readAskPromptInvitation(ctx, tx, id, email)
		if err != nil {
			return err
		}
		round, err := readAskPromptRound(ctx, tx, id)
		if err != nil {
			return err
		}
		known := false
		for _, pair := range round.Development {
			if pair.CaseID == vote.CaseID {
				known = true
				break
			}
		}
		if !known || round.Dataset != dataset {
			return ErrNotFound
		}
		choice := vote.Choice
		if choice != "tie" {
			if (choice == "a") == AskPromptBaselineFirst(seed, vote.CaseID) {
				choice = "baseline"
			} else {
				choice = "candidate"
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO ask_prompt_votes(round_id,email,case_id,choice,reason,updated_at)
			VALUES (?,?,?,?,?,?) ON CONFLICT(round_id,email,case_id) DO UPDATE SET
			choice=excluded.choice,reason=excluded.reason,updated_at=excluded.updated_at`, id, email, vote.CaseID, choice, vote.Reason, Now())
		return err
	})
}

func (s *Store) AskPromptVotes(ctx context.Context, id, email string) ([]AskPromptVote, error) {
	rows, err := s.DB().QueryContext(ctx, "SELECT email,case_id,choice,reason FROM ask_prompt_votes WHERE round_id=? AND (?='' OR email=?) ORDER BY case_id,email", id, email, email)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	votes := []AskPromptVote{}
	for rows.Next() {
		var vote AskPromptVote
		if err := rows.Scan(&vote.Email, &vote.CaseID, &vote.Choice, &vote.Reason); err != nil {
			return nil, err
		}
		votes = append(votes, vote)
	}
	return votes, rows.Err()
}

func (s *Store) AskPromptReviewers(ctx context.Context, id string) ([]AskPromptReviewer, error) {
	rows, err := s.DB().QueryContext(ctx, "SELECT email,revoked_at FROM ask_prompt_reviewers WHERE round_id=? ORDER BY email", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reviewers := []AskPromptReviewer{}
	for rows.Next() {
		var reviewer AskPromptReviewer
		if err := rows.Scan(&reviewer.Email, &reviewer.RevokedAt); err != nil {
			return nil, err
		}
		reviewers = append(reviewers, reviewer)
	}
	return reviewers, rows.Err()
}
