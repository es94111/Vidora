package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

const (
	readingSplitterVersion = 1
	readingFormatVersion   = 1
)

func readingTypeIndex(kind string) int {
	return slices.IndexFunc(readingTypes, func(candidate readingType) bool { return candidate.Kind == kind })
}

func (s *Server) readSpeechDocument(ctx context.Context, key store.ReadingSpeechDocument) (string, []string, error) {
	index := readingTypeIndex(key.Kind)
	if index < 0 {
		return "", nil, store.ErrNotFound
	}
	isTranscript := strings.HasPrefix(key.Kind, "transcript_")
	var segments []map[string]any
	if isTranscript {
		var err error
		segments, err = s.store.ListSegments(ctx, key.VideoID, &key.Owner)
		if err != nil {
			return "", nil, err
		}
	}
	docs, err := s.readingDocumentsFor(ctx, key.VideoID, &key.Owner, segments, readingTypes[index:index+1])
	if err != nil {
		return "", nil, err
	}
	body := textOf(docs[0]["body"])
	return readingvoice.Revision(body), readingvoice.Parts(body, isTranscript), nil
}

func (s *Server) speechSettings(ctx context.Context, key store.ReadingSpeechDocument,
	revision, provider, voice string) (store.ReadingSpeechSettings, error) {
	var preferences store.ReadingVoicePreferences
	if provider == readingvoice.ElevenLabs {
		var err error
		preferences, err = s.store.ReadingVoicePreferences(ctx, key.Owner, provider)
		if err != nil {
			return store.ReadingSpeechSettings{}, err
		}
		if voice == "" {
			voice = preferences.DefaultVoiceID
		}
	}
	resolved, err := s.readingSpeech.ResolveSynthesis(provider, voice)
	if err != nil {
		return store.ReadingSpeechSettings{}, err
	}
	for _, preset := range preferences.Presets {
		if preset.VoiceID == resolved.Voice {
			resolved.VoiceLabel = preset.Label
			break
		}
	}
	language := "zh"
	switch {
	case strings.HasSuffix(key.Kind, "_bilingual"):
		language = "bilingual"
	case strings.HasSuffix(key.Kind, "_original"):
		video, err := s.store.GetVideo(ctx, key.VideoID, &key.Owner)
		if err != nil {
			return store.ReadingSpeechSettings{}, err
		}
		language = textOf(video["detected_language"])
		if language == "" {
			language = "und"
		}
	}
	sum := sha256.Sum256([]byte(resolved.OutputProfile))
	return store.ReadingSpeechSettings{
		Language: language, Revision: revision, Provider: provider, Model: resolved.Model, Voice: resolved.Voice,
		VoiceLabel: resolved.VoiceLabel, Digest: hex.EncodeToString(sum[:]), SplitterVersion: readingSplitterVersion,
		FormatVersion: readingFormatVersion,
	}, nil
}

func (s *Server) SetReadingSpeechActive(active bool) { s.readingSpeechActive.Store(active) }

// StartReadingSpeechWorker adopts saved-reading jobs without touching the
// video's transcription/summary queue. Draining leaves current leases intact.
func (s *Server) StartReadingSpeechWorker(parent context.Context, active bool) func() {
	s.SetReadingSpeechActive(active)
	if s.store == nil || s.mediaStorage() == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	workers.Go(func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		sweep := time.NewTicker(time.Minute)
		defer ticker.Stop()
		defer sweep.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.readingSpeechActive.Load() {
					s.tickReadingSpeech(ctx)
				}
			case <-sweep.C:
				if s.readingSpeechActive.Load() {
					s.cleanReadingSpeech(ctx)
				}
			}
		}
	})
	return func() { cancel(); workers.Wait() }
}

func (s *Server) tickReadingSpeech(ctx context.Context) {
	next, err := s.store.NextReadingSpeechPart(ctx)
	if err != nil {
		s.logReadingSpeechError(ctx, err)
		return
	}
	generation, err := s.store.ReadingSpeechGeneration(ctx, next.Owner, next.VideoID, next.GenerationID)
	if err != nil || generation == nil {
		s.logReadingSpeechError(ctx, err)
		return
	}
	_, err = s.runSavedSpeechPart(ctx, generation, next.Part)
	s.logReadingSpeechError(ctx, err)
}

func (s *Server) logReadingSpeechError(ctx context.Context, err error) {
	var classified *readingvoice.Failure
	if err == nil || ctx.Err() != nil || errors.Is(err, store.ErrNotFound) ||
		errors.Is(err, store.ErrReadingSpeechChanged) || errors.As(err, &classified) {
		return
	}
	s.logger.Warn("朗讀背景工作未完成", "error", store.Redact(err.Error()))
}

func (s *Server) withSpeechSlot(ctx context.Context, run func() error) error {
	token, err := s.store.AcquireReadingSpeechSlot(ctx)
	if err != nil {
		return err
	}
	if token == "" {
		return readingvoice.SavedFailure(readingvoice.CodeServiceBusy)
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		s.logReadingSpeechError(release, s.store.ReleaseReadingSpeechSlot(release, token))
	}()
	return run()
}

func (s *Server) runSavedSpeechPart(ctx context.Context, generation *store.ReadingSpeechGeneration, part int) (string, error) {
	if !s.readingSpeechActive.Load() {
		return "", readingvoice.SavedFailure(readingvoice.CodeServiceBusy)
	}
	work, err := s.store.ClaimReadingSpeechPart(ctx, generation.ID, part)
	if err != nil || work == nil {
		return "", err
	}
	// Hold onto the bytes through a browser disconnect; leases still bound
	// the worker and a replacement can recover from the private receipt.
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 150*time.Second)
	defer cancel()
	if work.Dispatched {
		return s.recoverReadingSpeechPart(settle, generation, work)
	}
	parts, err := s.verifyReadingSpeechInput(settle, generation)
	if err != nil {
		if errors.Is(err, store.ErrReadingSpeechChanged) || errors.Is(err, store.ErrNotFound) {
			if generation.State == store.ReadingSpeechCandidate {
				_ = s.store.StaleReadingSpeech(settle, generation.ID)
			}
			_ = s.store.FailReadingSpeechPart(settle, work, "reading_changed", true)
		} else {
			_ = s.store.YieldReadingSpeechPart(settle, work)
		}
		return "", err
	}
	if !slices.Contains(s.readingSpeech.Providers(settle), generation.Provider) {
		failure := readingvoice.SavedFailure(readingvoice.CodeUnavailable)
		event := readingGenerationEvent(generation, work)
		event.AttemptID = speechEventID("availability", work.AttemptID)
		record := s.trackReadingSpeech(event, generation.Provider, parts[part], time.Now(), nil, failure)
		_ = s.store.FailReadingSpeechPart(settle, work, failure.Code, false)
		return record, failure
	}
	return s.generateReadingSpeechPart(settle, generation, work, parts[part])
}

func (s *Server) verifyReadingSpeechInput(ctx context.Context, g *store.ReadingSpeechGeneration) ([]string, error) {
	var disabled bool
	err := s.store.DB().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM admin_users WHERE email=? AND (enabled=0 OR membership_role='guest'))",
		g.Owner).Scan(&disabled)
	if err != nil {
		return nil, err
	}
	if disabled && access.Role(g.Owner) == "" {
		return nil, store.ErrNotFound
	}
	revision, parts, err := s.readSpeechDocument(ctx, g.ReadingSpeechDocument)
	if err != nil {
		return nil, err
	}
	if revision != g.Revision || len(parts) != g.Total {
		return nil, store.ErrReadingSpeechChanged
	}
	current, err := s.speechSettings(ctx, g.ReadingSpeechDocument, revision, g.Provider, g.Voice)
	if err != nil {
		return nil, err
	}
	if !g.ReadingSpeechSettings.Matches(current) {
		return nil, store.ErrReadingSpeechChanged
	}
	return parts, nil
}

func readingGenerationEvent(g *store.ReadingSpeechGeneration, work *store.ReadingSpeechWork) usage.TrackEvent {
	return usage.TrackEvent{
		AttemptID: work.AttemptID, GenerationID: g.ID, Owner: g.Owner, Operation: "reading_tts",
		VideoID: g.VideoID, Model: g.Model, RequestID: work.RequestID,
		SegmentRef: fmt.Sprintf("part:%d", work.Part),
	}
}
