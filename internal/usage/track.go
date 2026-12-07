package usage

import (
	"context"
	"errors"
	"log"

	"github.com/es94111/vidora/internal/store"
)

// Statuses a tracked event can end in. Success and error describe an upstream
// call that actually happened; local_error and cancelled never reached the
// provider, so reports can keep them out of upstream usage.
const (
	StatusSuccess    = "success"
	StatusError      = "error"
	StatusLocalError = "local_error"
	StatusCancelled  = "cancelled"
	StatusCacheHit   = "cache_hit"
)

// TrackEvent is one finished upstream attempt (or a same-shaped local
// outcome) that is recorded without charging anything: no share claim, no
// anonymous spend, no monthly question quota and no cost-ledger reservation.
// It exists for callers the reserve/settle path does not fit — reading TTS,
// transcription clips and the Ask web search — whose providers do not report
// the token pair the ledger bills, or whose work must never draw on the
// question quota.
type TrackEvent struct {
	AttemptID    string // Internal, stable ID for retried persistence.
	GenerationID string
	Owner        string
	Operation    string
	// Kind is the ai_usage kind: "tts", "transcription" or "search".
	Kind      string
	ServiceID string
	// ServiceName is the human label; empty falls back to ServiceID.
	ServiceName string
	Model       string
	VideoID     string
	JobID       string
	// SegmentRef locates the piece of work inside the video or job: the
	// reading part ("part:3") or transcription clip ("clip:5").
	SegmentRef string
	// RequestID groups the attempts of one logical user action. Empty means
	// the attempt stands alone and the row id is used instead.
	RequestID string
	Status    string
	// DurationMS is the wall time of the attempt itself.
	DurationMS int64
	// ErrorCode is the stable normalised failure class ("" on success) and
	// ErrorMessage its safe, already-redacted summary. Both are stored
	// verbatim after a defence-in-depth redaction pass; callers must never
	// put provider bodies, credentials or user content in either.
	ErrorCode    string
	ErrorMessage string
	// UpstreamStatus is the provider's HTTP status, nil when no response
	// was received (network failure, local refusal, cancellation).
	UpstreamStatus *int
	// ProviderRequestID is the provider's own request identifier, kept only
	// after the caller validated its shape.
	ProviderRequestID string
	// ReportedChars is the character count the provider itself reported
	// (ElevenLabs' character-cost header); EstimatedChars is the local rune
	// count of the submitted text. The two are never mixed, and an
	// unreported side stays nil rather than becoming a fake zero — and
	// neither is ever converted into tokens or money.
	ReportedChars  *int64
	EstimatedChars *int64
	// InputTokens and OutputTokens are for providers that do report a token
	// pair (transcription); TTS leaves them nil.
	InputTokens  *int64
	OutputTokens *int64
	// ErrorSource, when non-empty, also writes one service_errors row under
	// this source sharing the usage row's id, so one event code finds the
	// failure in both admin logs. Only failure statuses write it.
	ErrorSource string
}

// Track records one finished event and returns its row id (the attempt id an
// event code is derived from). Recording is a single short transaction; the
// caller passes a bounded, detached context so a disconnected browser cannot
// strand the write, and a failed write is returned for the caller to log —
// tracking must never make the caller repeat an upstream call.
func (s *Service) Track(ctx context.Context, ev TrackEvent) (string, error) {
	if s == nil || s.DB == nil {
		return "", errNoDatabase
	}
	id := ev.AttemptID
	if id == "" {
		id = s.NewID()
	}
	now := s.Now()
	requestID := ev.RequestID
	if requestID == "" {
		requestID = ev.JobID
	}
	serviceName := ev.ServiceName
	if serviceName == "" {
		serviceName = ev.ServiceID
	}
	operation := truncateRunes(ev.Operation, operationLimit)
	message := truncateRunes(store.Redact(ev.ErrorMessage), 2000)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, operation, "+
			"video_id, job_id, status, input_tokens, output_tokens, duration_ms, error, created_at, finished_at, "+
			"activity_actor, activity_share_id, activity_viewer_type, "+
			"request_id, provider_request_id, upstream_status, error_code, reported_chars, estimated_chars, segment_ref, generation_id) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', 'account', ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING",
		id, ev.Owner, ev.ServiceID, serviceName, ev.Kind, ev.Model, operation,
		ev.VideoID, ev.JobID, ev.Status, ev.InputTokens, ev.OutputTokens, ev.DurationMS, message, now, now,
		ev.Owner, requestID, ev.ProviderRequestID, ev.UpstreamStatus, ev.ErrorCode, ev.ReportedChars, ev.EstimatedChars,
		ev.SegmentRef, ev.GenerationID)
	if err != nil {
		return "", err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if inserted == 1 && ev.ErrorSource != "" && (ev.Status == StatusError || ev.Status == StatusLocalError) {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO service_errors(id, owner, source, operation, service_id, job_id, video_id, message, created_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, truncateRunes(ev.Owner, 254), ev.ErrorSource, operation,
			ev.ServiceID, ev.JobID, ev.VideoID, message, now); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

// TrackQuiet is Track for fire-and-forget callers: a failed write is logged
// redacted (the structured fallback when the database itself is down) and
// never propagated, so telemetry can neither fail the user's action nor make
// it repeat an upstream call.
func (s *Service) TrackQuiet(ctx context.Context, ev TrackEvent) string {
	id, err := s.Track(ctx, ev)
	if err != nil {
		log.Printf("AI 事件紀錄失敗：operation=%s kind=%s status=%s attempt_id=%s generation_id=%s error=%s",
			ev.Operation, ev.Kind, ev.Status, ev.AttemptID, ev.GenerationID, store.Redact(err.Error()))
		return ""
	}
	return id
}

var errNoDatabase = errors.New("usage: 沒有可用的資料庫")
