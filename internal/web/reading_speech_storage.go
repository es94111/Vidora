package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

const readingStorageTimeout = 15 * time.Second

var errSavedSpeechDamaged = errors.New("saved speech object does not match its receipt")

// The receipt contains only metering and integrity metadata. Write it before
// the immutable MP3 so a new worker can discover both after a failed commit.
type readingSpeechReceipt struct {
	Size        int64
	SHA256      string
	FailureCode string
	ElapsedMS   int64
	Estimated   int64
	Reported    *int64
	HTTPStatus  int
	ProviderID  string
}

func speechChecksum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func speechEventID(parts ...string) string {
	digest := sha256.New()
	for _, part := range parts {
		digest.Write([]byte{0})
		digest.Write([]byte(part))
	}
	return hex.EncodeToString(digest.Sum(nil)[:16])
}

func (s *Server) readSpeechObject(parent context.Context, key string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, readingStorageTimeout)
	defer cancel()
	storage := s.mediaStorage()
	body, err := media.OpenObject(ctx, storage, key)
	if errors.Is(err, os.ErrNotExist) {
		if _, cloud := storage.(*media.S3Storage); cloud && s.dataDir != "" {
			// During Local → S3/MEGA migration the source is still private
			// until the destination copy verifies.
			local := &media.LocalStorage{Root: filepath.Join(s.dataDir, "media")}
			body, err = media.OpenObject(ctx, local, key)
		}
	}
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errSavedSpeechDamaged
	}
	return data, err
}

func (s *Server) writeSpeechObject(parent context.Context, key, contentType string, data []byte) error {
	var err error
	for range 2 {
		ctx, cancel := context.WithTimeout(parent, readingStorageTimeout)
		err = media.SaveDurableObject(ctx, s.mediaStorage(), s.dataDir, key, contentType, data)
		cancel()
		if err == nil || parent.Err() != nil {
			return err
		}
	}
	return err
}

func (s *Server) generateReadingSpeechPart(ctx context.Context, g *store.ReadingSpeechGeneration,
	work *store.ReadingSpeechWork, spoken string) (string, error) {
	var result *readingvoice.Result
	var failure error
	started := time.Now()
	err := s.withSpeechSlot(ctx, func() error {
		if err := s.store.MarkReadingSpeechDispatched(ctx, work); err != nil {
			return err
		}
		result, failure = s.readingSpeech.Synthesize(ctx, g.Provider, g.Voice, spoken)
		return nil
	})
	if err != nil {
		_ = s.store.YieldReadingSpeechPart(ctx, work)
		return "", err
	}

	if failure == nil && result == nil {
		failure = readingvoice.SavedFailure(readingvoice.CodeInvalidAudio)
	}
	var validationErr error
	receipt := readingSpeechReceipt{ElapsedMS: time.Since(started).Milliseconds(), Estimated: int64(utf8.RuneCountInString(spoken))}
	if failure == nil {
		receipt.Reported, receipt.HTTPStatus, receipt.ProviderID = result.ReportedChars, result.UpstreamStatus, result.ProviderRequestID
		// The saved identity must reflect the actual synthesis.
		if result.Model != g.Model || result.Voice != g.Voice {
			failure = readingvoice.SavedFailure(readingvoice.CodeModelParameter)
		} else {
			receipt.Size, receipt.SHA256 = int64(len(result.Audio)), speechChecksum(result.Audio)
			validationErr = readingvoice.ValidateSavedMP3(ctx, result.Audio)
			if errors.Is(validationErr, readingvoice.ErrInvalidMP3) {
				failure = readingvoice.SavedFailure(readingvoice.CodeInvalidAudio)
			}
		}
	}
	if failure != nil {
		receipt.FailureCode = readingvoice.CodeUnknown
		var classified *readingvoice.Failure
		if errors.As(failure, &classified) {
			receipt.FailureCode = classified.Code
			if result == nil {
				receipt.Reported, receipt.HTTPStatus, receipt.ProviderID = classified.ReportedChars, classified.HTTPStatus, classified.ProviderRequestID
			}
		}
	}
	encoded, err := json.Marshal(receipt)
	if err == nil {
		err = s.writeSpeechObject(ctx, work.StagingKey+".json", "application/json", encoded)
	}
	recordID := s.recordReadingReceipt(g, work, receipt)
	if failure != nil {
		_ = s.failReadingReceipt(ctx, work, receipt, recordID)
		return recordID, failure
	}
	if err != nil {
		return s.savedSpeechStorageFailure(ctx, g, work, err, true)
	}
	if err := s.writeSpeechObject(ctx, work.StagingKey, "audio/mpeg", result.Audio); err != nil {
		// A timed-out PUT may still have committed. Retain the receipt and
		// let the retry verify it before considering another upstream call.
		return s.savedSpeechStorageFailure(ctx, g, work, err, false)
	}
	if validationErr != nil {
		return s.savedSpeechStorageFailure(ctx, g, work, validationErr, false)
	}
	return recordID, s.publishReadingReceipt(ctx, g, work, receipt)
}

func (s *Server) recoverReadingSpeechPart(ctx context.Context, g *store.ReadingSpeechGeneration,
	work *store.ReadingSpeechWork) (string, error) {
	receipt, err := s.readReadingReceipt(ctx, work.StagingKey)
	if errors.Is(err, os.ErrNotExist) {
		// No receipt after the previous worker's bounded lease. We cannot
		// know whether the provider accepted the request.
		receipt := readingSpeechReceipt{FailureCode: readingvoice.CodeTimeout}
		record := s.recordReadingReceipt(g, work, receipt)
		_ = s.store.FailReadingSpeechPart(ctx, work, store.ReadingSpeechProblem{Code: receipt.FailureCode, EventID: record, NeedsNewAttempt: true})
		return record, readingvoice.SavedFailure(receipt.FailureCode)
	}
	if err != nil {
		return s.savedSpeechStorageFailure(ctx, g, work, err, errors.Is(err, errSavedSpeechDamaged))
	}
	recordID := s.recordReadingReceipt(g, work, receipt)
	if receipt.FailureCode != "" {
		_ = s.failReadingReceipt(ctx, work, receipt, recordID)
		return recordID, readingvoice.SavedFailure(receipt.FailureCode)
	}
	audio, err := s.verifiedSpeechBytes(ctx, work.StagingKey, receipt.Size, receipt.SHA256)
	if err != nil {
		return s.savedSpeechStorageFailure(ctx, g, work, err, errors.Is(err, os.ErrNotExist) || errors.Is(err, errSavedSpeechDamaged))
	}
	if err := readingvoice.ValidateSavedMP3(ctx, audio); err != nil {
		if errors.Is(err, readingvoice.ErrInvalidMP3) {
			failure := readingvoice.SavedFailure(readingvoice.CodeInvalidAudio)
			_ = s.store.FailReadingSpeechPart(ctx, work, store.ReadingSpeechProblem{Code: failure.Code, EventID: recordID,
				UpstreamStatus: receipt.HTTPStatus, NeedsNewAttempt: true})
			return recordID, failure
		}
		return s.savedSpeechStorageFailure(ctx, g, work, err, false)
	}
	return recordID, s.publishReadingReceipt(ctx, g, work, receipt)
}

func (s *Server) failReadingReceipt(ctx context.Context, work *store.ReadingSpeechWork, receipt readingSpeechReceipt, recordID string) error {
	return s.store.FailReadingSpeechPart(ctx, work, store.ReadingSpeechProblem{Code: receipt.FailureCode,
		EventID: recordID, UpstreamStatus: receipt.HTTPStatus, NeedsNewAttempt: true})
}

func (s *Server) readReadingReceipt(ctx context.Context, key string) (readingSpeechReceipt, error) {
	var receipt readingSpeechReceipt
	data, err := s.readSpeechObject(ctx, key+".json", 4096)
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return receipt, errSavedSpeechDamaged
	}
	return receipt, nil
}

func (s *Server) recordReadingReceipt(g *store.ReadingSpeechGeneration, work *store.ReadingSpeechWork, receipt readingSpeechReceipt) string {
	event := readingGenerationEvent(g, work)
	event.Kind, event.ServiceID, event.ErrorSource = "tts", "reading-tts-"+g.Provider, "reading-tts"
	event.ServiceName = "朗讀 TTS / " + readingvoice.DisplayName(g.Provider)
	event.ProviderRequestID, event.ReportedChars = receipt.ProviderID, receipt.Reported
	event.DurationMS = receipt.ElapsedMS
	if receipt.Estimated > 0 {
		event.EstimatedChars = &receipt.Estimated
	}
	if receipt.HTTPStatus > 0 {
		event.UpstreamStatus = &receipt.HTTPStatus
	}
	event.Status = usage.StatusSuccess
	if receipt.FailureCode != "" {
		failure := readingvoice.SavedFailure(receipt.FailureCode)
		event.Status, event.ErrorCode, event.ErrorMessage = usage.StatusError, failure.Code, failure.Message
		if receipt.HTTPStatus == 0 && failure.Code != readingvoice.CodeNetwork && failure.Code != readingvoice.CodeTimeout {
			event.Status = usage.StatusLocalError
		}
	}
	recordID := s.trackSavedSpeechEvent(event)
	if recordID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		s.logReadingSpeechError(ctx, s.store.MarkReadingSpeechMetered(ctx, work.AttemptID, recordID, receipt.FailureCode))
	}
	if recordID == "" && s.usage != nil {
		// TrackQuiet logs this same attempt ID when the database is down.
		// Reconciliation will write it once the durable receipt is readable.
		return work.AttemptID
	}

	return recordID
}

func (s *Server) trackSavedSpeechEvent(event usage.TrackEvent) string {
	if s.usage == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.usage.TrackQuiet(ctx, event)
}

func (s *Server) publishReadingReceipt(ctx context.Context, g *store.ReadingSpeechGeneration,
	work *store.ReadingSpeechWork, receipt readingSpeechReceipt) error {
	revision, _, err := s.readSpeechDocument(ctx, g.ReadingSpeechDocument)
	if err == nil && revision != g.Revision {
		_ = s.store.StaleReadingSpeech(ctx, g.ID)
		_ = s.store.FailReadingSpeechPart(ctx, work, store.ReadingSpeechProblem{Code: "reading_changed", NeedsNewAttempt: true})
		return store.ErrReadingSpeechChanged
	}
	if err == nil {
		err = s.store.FinishReadingSpeechPart(ctx, g, work, receipt.Size, receipt.SHA256)
	}
	if err != nil && !errors.Is(err, store.ErrReadingSpeechChanged) && !errors.Is(err, store.ErrNotFound) {
		// An ambiguous commit can already have settled. Yield is fenced by
		// the token so it can only requeue a part that did not settle.
		_ = s.store.YieldReadingSpeechPart(ctx, work)
		_, _ = s.logSpeechStorageFailure(g, work, err)
	}
	return err
}

func (s *Server) savedSpeechStorageFailure(ctx context.Context, g *store.ReadingSpeechGeneration,
	work *store.ReadingSpeechWork, err error, mayNeedNew bool) (string, error) {
	recordID, failure := s.logSpeechStorageFailure(g, work, err)
	_ = s.store.FailReadingSpeechPart(ctx, work, store.ReadingSpeechProblem{Code: readingvoice.CodeStorageFailed,
		EventID: recordID, NeedsNewAttempt: mayNeedNew})
	return recordID, failure
}

func (s *Server) logSpeechStorageFailure(g *store.ReadingSpeechGeneration, work *store.ReadingSpeechWork, err error) (string, error) {
	s.logger.Warn("朗讀音檔提交失敗", "generation_id", g.ID, "part", work.Part, "error", store.Redact(err.Error()))
	failure := readingvoice.SavedFailure(readingvoice.CodeStorageFailed)
	failure.Message = "朗讀音檔暫時無法保存或讀取。"
	event := readingGenerationEvent(g, work)
	event.AttemptID = speechEventID("storage", work.AttemptID)
	event.Operation, event.Kind = "reading_tts_storage", "tts"
	event.ServiceID, event.ErrorSource = "reading-tts-"+g.Provider, "reading-tts"
	event.Status, event.ErrorCode, event.ErrorMessage = usage.StatusLocalError, failure.Code, failure.Message
	return s.trackSavedSpeechEvent(event), failure
}

func (s *Server) verifiedSpeechBytes(ctx context.Context, key string, size int64, checksum string) ([]byte, error) {
	if size < 1 || size > readingvoice.MaxAudioBytes || !hasSHA256HexLength(checksum) {
		return nil, errSavedSpeechDamaged
	}
	data, err := s.readSpeechObject(ctx, key, size)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size || speechChecksum(data) != checksum {
		return nil, errSavedSpeechDamaged
	}
	return data, nil
}

func hasSHA256HexLength(value string) bool { return len(value) == sha256.Size*2 }

func (s *Server) reconcileReadingReceipts(ctx context.Context) {
	if s.usage == nil {
		return
	}
	attempts, err := s.store.ReadingSpeechUnmeteredAttempts(ctx)
	if err != nil {
		s.logReadingSpeechError(ctx, err)
		return
	}
	for _, attempt := range attempts {
		if ctx.Err() != nil || !s.readingSpeechActive.Load() {
			return
		}
		admitted, err := s.store.DeferReadingSpeechMetering(ctx, attempt.Work.AttemptID)
		if err != nil || !admitted {
			s.logReadingSpeechError(ctx, err)
			continue
		}
		receipt, err := s.readReadingReceipt(ctx, attempt.Work.StagingKey)
		if errors.Is(err, os.ErrNotExist) {
			if !attempt.MayBeMissing {
				continue
			}
			// After the entire attempt window a missing receipt only tells
			// us the cost is unknown. It cannot justify another TTS call.
			receipt = readingSpeechReceipt{FailureCode: readingvoice.CodeTimeout}
		} else if err != nil {
			s.logReadingSpeechError(ctx, err)
			continue
		}
		s.recordReadingReceipt(&attempt.Generation, &attempt.Work, receipt)
	}
}

func (s *Server) cleanReadingSpeech(ctx context.Context) {
	s.reconcileReadingReceipts(ctx)
	s.logReadingSpeechError(ctx, s.store.PruneReadingSpeech(ctx))
	keys, err := s.store.ReadingSpeechOrphans(ctx)
	if err != nil {
		s.logReadingSpeechError(ctx, err)
		return
	}
	for _, orphan := range keys {
		if ctx.Err() != nil || !s.readingSpeechActive.Load() {
			return
		}
		storage := s.mediaStorage()
		var source media.Storage
		if _, cloud := storage.(*media.S3Storage); cloud && s.dataDir != "" {
			source = &media.LocalStorage{Root: filepath.Join(s.dataDir, "media")}
		}
		deleteObject := func(key string) error {
			err := media.DeleteDurableObject(ctx, storage, key)
			if source != nil {
				err = errors.Join(err, media.DeleteDurableObject(ctx, source, key))
			}
			return err
		}
		if err := deleteObject(orphan.Key); err != nil {
			s.logReadingSpeechError(ctx, err)
			continue
		}
		if orphan.KeepReceipt && s.usage != nil {
			continue
		}
		if err := deleteObject(orphan.Key + ".json"); err != nil {
			s.logReadingSpeechError(ctx, err)
			continue
		}
		s.logReadingSpeechError(ctx, s.store.ForgetReadingSpeechObject(ctx, orphan.Key))
	}
}
