package web

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// Media deletions are recorded in the same transaction as the video
// deletion, then retried by the sweep if the immediate attempt fails.
const (
	// pendingDeletionBatch bounds one sweep pass so a huge backlog cannot
	// monopolize the single database connection.
	pendingDeletionBatch = 100
	// pendingDeletionInterval is how often the sweep retries owed
	// deletions. Deletion is not latency-sensitive; a minute keeps a
	// failing backend from being hammered.
	pendingDeletionInterval = time.Minute
)

// discardMedia deletes stored objects now, counting the ones that
// disappeared. A missing object is not an error: the row is gone either
// way. Failures stay in the pending-deletion outbox for the sweep.
func (s *Server) discardMedia(ctx context.Context, keys any) int {
	removed := 0
	for _, key := range stringList(keys) {
		if key == "" {
			continue
		}
		if err := s.deletePendingObject(ctx, store.PendingDeletionStorage, key); err != nil {
			s.logger.Warn("媒體物件刪除失敗，已排入待清佇列", "key", key, "error", err)
			continue
		}
		removed++
	}
	return removed
}

// errStorageNotConfigured marks a sweep pass on a deployment without a
// media backend: owed storage deletions wait instead of failing.
var errStorageNotConfigured = errors.New("媒體儲存未設定")

// deletePendingObject attempts one owed deletion and settles its outbox
// row: success removes the row, failure records the attempt.
func (s *Server) deletePendingObject(ctx context.Context, kind, key string) error {
	err := s.attemptPendingDeletion(kind, key)
	s.settlePendingDeletion(ctx, kind, key, err)
	return err
}

// settlePendingDeletion writes the attempt outcome back to the outbox.
// Bookkeeping uses a detached context so a disconnected client cannot
// strand the row in a state that disagrees with the object store.
func (s *Server) settlePendingDeletion(ctx context.Context, kind, key string, err error) {
	if s.store == nil {
		return
	}
	bookkeeping, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err == nil {
		if completeErr := s.store.CompletePendingDeletion(bookkeeping, kind, key); completeErr != nil {
			// The object is gone; a leftover row only costs one idempotent
			// retry by the sweep.
			s.logger.Warn("清除待刪紀錄失敗", "kind", kind, "key", key, "error", completeErr)
		}
		return
	}
	// Make sure the row exists even for callers that did not write it
	// ahead, then record the failed attempt on it.
	if enqueueErr := s.store.EnqueuePendingDeletions(bookkeeping, kind, []string{key}); enqueueErr != nil {
		s.logger.Warn("記錄待刪物件失敗", "kind", kind, "key", key, "error", enqueueErr)
		return
	}
	if failErr := s.store.FailPendingDeletion(bookkeeping, kind, key, err); failErr != nil {
		s.logger.Warn("記錄待刪物件失敗次數失敗", "kind", kind, "key", key, "error", failErr)
	}
}

// attemptPendingDeletion performs the actual delete for one outbox row.
func (s *Server) attemptPendingDeletion(kind, key string) error {
	switch kind {
	case store.PendingDeletionStorage:
		storage := s.mediaStorage()
		if storage == nil {
			return errStorageNotConfigured
		}
		return storage.Delete(key)
	default:
		return errors.New("未知的待刪物件種類：" + kind)
	}
}

func (s *Server) SweepPendingDeletions(ctx context.Context) {
	if s.store == nil {
		return
	}
	if err := s.store.ReconcileDeletedVideoOrphans(ctx); err != nil {
		s.logger.Warn("清理刪除影片孤兒列失敗", "error", err)
	}
	pending, err := s.store.ListPendingStorageDeletions(ctx, pendingDeletionBatch)
	if err != nil {
		s.logger.Warn("讀取待刪物件佇列失敗", "error", err)
		return
	}
	for _, item := range pending {
		if ctx.Err() != nil {
			return
		}
		err := s.attemptPendingDeletion(item.Kind, item.ObjectKey)
		if errors.Is(err, errStorageNotConfigured) {
			// Nothing can succeed until a backend is configured. The attempt count is
			// left untouched, but updated_at is stamped so the row
			// rotates behind deletions that can make progress instead of
			// starving them behind the batch limit.
			if touchErr := s.store.TouchPendingDeletion(ctx, item.Kind, item.ObjectKey); touchErr != nil {
				s.logger.Warn("待刪物件輪替紀錄失敗", "kind", item.Kind,
					"key", item.ObjectKey, "error", touchErr)
			}
			s.logger.Warn("待刪物件的後端尚未就緒，保留紀錄等待", "kind", item.Kind,
				"key", item.ObjectKey, "error", err)
			continue
		}
		s.settlePendingDeletion(ctx, item.Kind, item.ObjectKey, err)
		if err == nil {
			continue
		}
		s.logger.Warn("待刪物件重試仍失敗", "kind", item.Kind, "key", item.ObjectKey,
			"attempts", item.Attempts+1, "error", err)
	}
}

func (s *Server) SetPendingDeletionsActive(active bool) {
	s.pendingDeletionsActive.Store(active)
}

// StartPendingDeletionSweep retries owed object deletions in the
// background. Only the active deployment role runs it, mirroring the
// reading-speech worker: a candidate or draining instance must not delete
// objects out from under the instance still serving.
func (s *Server) StartPendingDeletionSweep(parent context.Context, active bool) func() {
	s.SetPendingDeletionsActive(active)
	if s.store == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	workers.Go(func() {
		ticker := time.NewTicker(pendingDeletionInterval)
		defer ticker.Stop()
		for {
			if s.pendingDeletionsActive.Load() {
				s.SweepPendingDeletions(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	return func() { cancel(); workers.Wait() }
}
