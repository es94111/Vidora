package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"sync"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

const (
	// voteReadingsKey keeps what each recogniser heard until the sentences were read.
	// voteReadKey keeps the answers so far, by batch, so a restart pays for none twice.
	voteReadingsKey   = "vote_readings"
	voteReadKey       = "vote_read"
	voteReaderWorkers = 8
)

// readingsToKeep is the part of the three texts readVotes needs, or nothing while the reader
// is off. Every answer about a job carries its checkpoint, so it stays small: a sentence
// nobody has to decide is only context for its neighbours.
func (s *Server) readingsToKeep(ctx context.Context, readings []ai.VoteReading) ([]ai.VoteReading, error) {
	if len(readings) == 0 || s.admin == nil {
		return nil, nil
	}
	settings, err := s.admin.VoteReader(ctx)
	if err != nil || !settings.Enabled {
		return nil, err
	}
	for i, reading := range readings {
		if len(reading.Heard) == 3 && !reading.Disputed() {
			readings[i].Heard = nil
		}
	}
	return readings, nil
}

// readVotes lets a model decide the sentences the recognisers heard differently, with all
// three texts in front of it. It returns the new text of the sentences it changed.
//
// It is an improvement on the vote, which already stands: what cannot be read for a reason
// that will not pass stays as voted, with a warning.
func (s *Server) readVotes(ctx context.Context, job *jobs.Context, video map[string]any) (map[int64]string, error) {
	var readings []ai.VoteReading
	if err := checkpointInto(job, voteReadingsKey, &readings); err != nil || len(readings) == 0 || s.admin == nil {
		return nil, err
	}
	// Somebody wrote to the transcript since, or the result is already in it.
	revision := int(numberOf(video["current_subtitle_revision"]))
	if checkpointInt(job, "subtitle_revision", revision) != revision {
		return nil, nil
	}
	settings, err := s.admin.VoteReader(ctx)
	if err != nil || !settings.Enabled {
		return nil, err
	}
	if len(readings[0].Heard) == 1 {
		warn(ctx, job, "Mac 上的轉錄程式還不會回傳三份文字，這次沿用投票結果。請更新 Mac 的 scripts/cohere/local_stt.py 後重新啟動。")
		return nil, nil
	}
	places := []int{}
	for i, reading := range readings {
		if reading.Disputed() {
			places = append(places, i)
		}
	}
	if len(places) == 0 {
		return nil, nil
	}
	provider, err := s.voteReaderProvider(ctx, settings.ServiceID)
	if err != nil {
		return nil, err
	}
	if !ai.HasAPIKey(provider) {
		warn(ctx, job, "三份文字判讀選的 AI 服務不存在、已停用或沒有金鑰，沿用投票結果。請到後台的「三份文字判讀」重新選擇。")
		return nil, nil
	}
	provider.Model, provider.Effort, provider.Fallbacks = settings.Model, settings.Effort, nil
	done := map[string]map[int64]string{}
	if err := checkpointInto(job, voteReadKey, &done); err != nil {
		return nil, err
	}
	if err := job.UseStage(ctx, store.StageAICorrect); err != nil {
		return nil, err
	}
	batches := [][]int{}
	for at := 0; at < len(places); at += ai.VoteReaderBatch {
		batches = append(batches, places[at:min(at+ai.VoteReaderBatch, len(places))])
	}
	if err := report(ctx, job, "判讀三份文字", nil, fmt.Sprintf("三個模型有 %d 句聽到的不一樣，由 %s 看三份文字決定。", len(places), safeModelLabel(provider.Model))); err != nil {
		return nil, err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "vote_read")
	failure := readVoteBatches(ctx, job, batches, done, func(batch []int) (map[int64]string, error) {
		messages := ai.VoteReaderMessages(settings.Prompt, settings.Terms, correctionTheme(job, video), readings, batch)
		for last := false; ; last = true {
			reply, err := complete(messages, true)
			if err != nil {
				return nil, err
			}
			if changed, err := ai.ReadVotes(reply, readings, batch); err == nil || last {
				return changed, err
			}
		}
	})
	if failure != nil && (jobStopError(ctx, failure) || resumableStageError(ctx, failure)) {
		return nil, failure
	}
	read, changed := 0, map[int64]string{}
	for _, batch := range batches {
		if answer, ok := done[voteBatchKey(batch)]; ok {
			read += len(batch)
			maps.Copy(changed, answer)
		}
	}
	note(ctx, job, fmt.Sprintf("看三份文字判讀了 %d 句，其中 %d 句改用更合理的寫法。", read, len(changed)))
	if read < len(places) {
		warn(ctx, job, fmt.Sprintf("有 %d 句沒有判讀成功，沿用投票結果：%s", len(places)-read, clipText(collapseSpaces(failure.Error()), 300)))
	}
	return changed, nil
}

// voteReaderProvider is the chosen chat service, or the one that proofreads.
func (s *Server) voteReaderProvider(ctx context.Context, serviceID string) (ai.Provider, error) {
	if serviceID == "" {
		return s.chatProvider(ctx)
	}
	provider, err := s.admin.ChatService(ctx, serviceID)
	if err != nil || provider == nil {
		return ai.Provider{}, err
	}
	return *provider, nil
}

// readVoteBatches asks about the batches that have no answer yet, a few side by side, and
// keeps each answer as it arrives. An answer nobody can use costs only its own batch. After
// any other failure no new batch starts, because the next would fail the same way.
func readVoteBatches(ctx context.Context, job *jobs.Context, batches [][]int, done map[string]map[int64]string,
	ask func([]int) (map[int64]string, error)) error {
	var mu sync.Mutex // guards done, failure and stopped
	var failure error
	stopped := false
	open := make(chan []int)
	var workers sync.WaitGroup
	for range voteReaderWorkers {
		workers.Go(func() {
			for batch := range open {
				answer, err := ask(batch)
				mu.Lock()
				if err == nil {
					done[voteBatchKey(batch)] = answer
					_, err = job.SaveCheckpoint(ctx, map[string]any{voteReadKey: maps.Clone(done)})
					stopped = stopped || err != nil
					_, _ = job.Report(ctx, fmt.Sprintf("判讀三份文字（%d／%d 批）", len(done), len(batches)), nil, "")
				} else if !errors.Is(err, ai.ErrVoteReply) {
					stopped = true
				}
				if err != nil && (failure == nil || errors.Is(failure, ai.ErrVoteReply)) {
					failure = err
				}
				mu.Unlock()
			}
		})
	}
	for _, batch := range batches {
		mu.Lock()
		_, answered := done[voteBatchKey(batch)]
		stop := stopped
		mu.Unlock()
		if answered {
			continue
		}
		if !stop {
			if err := job.Check(ctx); err != nil {
				mu.Lock()
				failure, stop = err, true
				mu.Unlock()
			}
		}
		if stop {
			break
		}
		open <- batch
	}
	close(open)
	workers.Wait()
	return failure
}

func voteBatchKey(batch []int) string { return strconv.Itoa(batch[0]) }

// checkpointInto reads a saved stage result. A job that never had it leaves the target.
func checkpointInto(job *jobs.Context, name string, target any) error {
	stored, ok := job.Checkpoint[name]
	if !ok || stored == nil {
		return nil
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
