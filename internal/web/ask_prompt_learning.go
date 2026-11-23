package web

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

var askPromptRoundID = regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (s *Server) askPromptProvider(ctx context.Context, tx *sql.Tx) (ai.Provider, string, error) {
	provider, err := s.chatProviderWithin(ctx, tx)
	if err != nil || strings.TrimSpace(provider.APIKey) == "" {
		return provider, "", errors.New("請先設定可使用的 Ask AI 聊天模型。")
	}
	if strings.TrimSpace(provider.Model) == "" {
		provider.Model = ai.ChatModelDefault(provider.BaseURL, provider.Protocol)
	}
	provider.ModelIsExplicit = true
	provider.Fallbacks = nil
	provider.Retry = &ai.RetryPolicy{}
	fingerprint := sha256.Sum256([]byte(strings.Join([]string{
		provider.ServiceID, provider.KeyID, provider.BaseURL, provider.Protocol, provider.Model, provider.APIKey,
	}, "\x00")))
	return provider, fmt.Sprintf("%x", fingerprint), nil
}

func askPromptAdminSuffix(suffix string) bool {
	return suffix == "ask-prompts" || strings.HasPrefix(suffix, "ask-prompts/")
}

func askPromptAdminError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return admin.New(http.StatusNotFound, "找不到評估輪次或提示詞版本。")
	case errors.Is(err, store.ErrAskPromptConflict):
		return admin.New(http.StatusConflict, "評估狀態、正式版本或參與者已變更。請重新整理後再試。")
	default:
		return err
	}
}

func askPromptAudit(ctx context.Context, actor, detail string) store.AskPromptAudit {
	return func(tx *sql.Tx, action, target string) error {
		return admin.Audit(ctx, tx, actor, action, target, detail)
	}
}

func invalidAskPrompt() error {
	return admin.New(http.StatusBadRequest, "請檢查 Ask AI Learning Loop 的輸入。")
}

func (s *Server) adminAskPrompt(ctx context.Context, method, suffix string, payload map[string]any, actor string) (int, any, error) {
	if s.store == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, "提示詞評估資料庫尚未就緒。")
	}
	if !account.IsFullAdmin(ctx, s.store, actor) {
		return 0, nil, admin.New(http.StatusForbidden, "只有完整管理員可以管理 Ask AI 提示詞。")
	}
	result, err := s.dispatchAskPrompt(ctx, method, suffix, payload, actor)
	if err != nil {
		return 0, nil, askPromptAdminError(err)
	}
	if method == http.MethodPost && result != nil {
		return http.StatusAccepted, result, nil
	}
	if result == nil {
		result = map[string]bool{"ok": true}
	}
	return http.StatusOK, result, nil
}

func (s *Server) dispatchAskPrompt(ctx context.Context, method, suffix string, payload map[string]any, actor string) (any, error) {
	switch suffix {
	case "ask-prompts":
		active, err := s.store.AskPromptActive(ctx)
		if err != nil {
			return nil, err
		}
		versions, err := s.store.AskPromptVersions(ctx)
		if err != nil {
			return nil, err
		}
		rounds, err := s.store.AskPromptRounds(ctx, "", "")
		return map[string]any{"active": active, "versions": versions, "rounds": rounds}, err
	case "ask-prompts/rounds":
		revision, valid := strictInteger(payload["baseline_revision"])
		parent, focus := textOf(payload["parent_id"]), strings.TrimSpace(textOf(payload["focus"]))
		if !valid || utf8.RuneCountInString(focus) > 500 || (parent != "" && !askPromptRoundID.MatchString(parent)) {
			return nil, invalidAskPrompt()
		}
		if parent != "" {
			previous, err := s.store.AskPromptRound(ctx, parent)
			if err != nil {
				return nil, err
			}
			if previous.Candidate == "" || previous.BaselineRevision != revision || previous.Dataset != askPromptDataset ||
				len(previous.Development) != store.AskPromptDevCases || previous.Development[len(previous.Development)-1].Candidate.Score == nil {
				return nil, store.ErrAskPromptConflict
			}
		}
		provider, fingerprint, err := s.askPromptProvider(ctx, nil)
		if err != nil {
			return nil, admin.New(http.StatusServiceUnavailable, err.Error())
		}
		round := store.AskPromptRound{ID: store.NewUUID(), Actor: actor, BaselineRevision: revision, ProviderFingerprint: fingerprint,
			Model: provider.Model, Dataset: askPromptDataset, ParentID: parent, Focus: focus}
		return map[string]string{"id": round.ID}, s.store.QueueAskPromptRound(ctx, round)
	case "ask-prompts/active":
		revision, valid := strictInteger(payload["expected_revision"])
		id, action := textOf(payload["version_id"]), textOf(payload["action"])
		if !valid || (action != "apply" && action != "rollback") || (id != "" && !askPromptRoundID.MatchString(id)) || (action == "apply" && id == "") {
			return nil, invalidAskPrompt()
		}
		var guard *store.AskPromptApplyGuard
		if action == "apply" {
			reportRevision := textOf(payload["report_revision"])
			decoded, err := hex.DecodeString(reportRevision)
			if err != nil || len(decoded) != sha256.Size {
				return nil, invalidAskPrompt()
			}
			guard = &store.AskPromptApplyGuard{
				Dataset: askPromptDataset, ReportRevision: reportRevision,
				ProviderFingerprint: func(tx *sql.Tx) (string, error) {
					_, fingerprint, err := s.askPromptProvider(ctx, tx)
					return fingerprint, err
				},
			}
		}
		return nil, s.store.ActivateAskPrompt(ctx, revision, id, actor, guard, askPromptAudit(ctx, actor, fmt.Sprintf("previous_revision=%d", revision)))
	}

	id, action, _ := strings.Cut(strings.TrimPrefix(suffix, "ask-prompts/rounds/"), "/")
	if !askPromptRoundID.MatchString(id) {
		return nil, store.ErrNotFound
	}
	if method == http.MethodGet {
		round, err := s.store.AskPromptRound(ctx, id)
		if err != nil {
			return nil, err
		}
		active, err := s.store.AskPromptActive(ctx)
		if err != nil {
			return nil, err
		}
		votes, err := s.store.AskPromptVotes(ctx, id, "")
		if err != nil {
			return nil, err
		}
		reviewers, err := s.store.AskPromptReviewers(ctx, id)
		cases := askPromptCasesFor(store.AskPromptDevelopment)
		if round.Phase == store.AskPromptHoldout {
			cases = append(cases, askPromptCasesFor(store.AskPromptHoldout)...)
		}
		canApply := round.Dataset == askPromptDataset && round.BaselineRevision == active.Revision && round.CanApply()
		if canApply {
			_, fingerprint, providerErr := s.askPromptProvider(ctx, nil)
			canApply = providerErr == nil && fingerprint == round.ProviderFingerprint
		}
		return map[string]any{"round": round, "can_apply": canApply, "cases": cases, "votes": votes, "reviewers": reviewers}, err
	}
	switch action {
	case "validate":
		_, fingerprint, err := s.askPromptProvider(ctx, nil)
		if err != nil {
			return nil, admin.New(http.StatusServiceUnavailable, err.Error())
		}
		return map[string]string{"id": id}, s.store.QueueAskPromptHoldout(ctx, id, actor, fingerprint, askPromptDataset)
	case "cancel":
		return nil, s.store.CancelAskPromptRound(ctx, id)
	case "reviewers":
		values, valid := payload["emails"].([]any)
		if !valid || len(values) > 100 {
			return nil, invalidAskPrompt()
		}
		emails := make([]string, 0, len(values))
		seen := make(map[string]bool, len(values))
		for _, value := range values {
			email := strings.ToLower(strings.TrimSpace(textOf(value)))
			if email == "" || len(email) > 254 || !strings.Contains(email, "@") || seen[email] {
				return nil, invalidAskPrompt()
			}
			seen[email] = true
			emails = append(emails, email)
		}
		return nil, s.store.SetAskPromptReviewers(ctx, id, emails, askPromptAudit(ctx, actor, fmt.Sprintf("reviewers=%d", len(emails))))
	case "review":
		side, caseID := textOf(payload["side"]), textOf(payload["case_id"])
		reason := strings.TrimSpace(textOf(payload["reason"]))
		grounding, g := payload["grounding"].(bool)
		timestamps, t := payload["timestamps"].(bool)
		followUp, f := payload["follow_up"].(bool)
		formula, m := payload["formula"].(bool)
		if (side != "baseline" && side != "candidate") || caseID == "" || !g || !t || !f || !m ||
			reason == "" || utf8.RuneCountInString(reason) > 1000 {
			return nil, invalidAskPrompt()
		}
		score := store.AskPromptScore{Grounding: grounding, Timestamps: timestamps, FollowUp: followUp, Formula: formula, Reason: reason}
		return nil, s.store.OverrideAskPromptScore(ctx, id, caseID, side, score, askPromptAudit(ctx, actor, reason))
	}
	return nil, store.ErrNotFound
}

type askPromptReviewSummary struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	Votes     int    `json:"votes"`
}

type askPromptReviewCase struct {
	ID         string           `json:"id"`
	Surface    string           `json:"surface"`
	Question   string           `json:"question"`
	Transcript string           `json:"transcript"`
	History    []map[string]any `json:"history,omitempty"`
	A          string           `json:"a"`
	B          string           `json:"b"`
	Choice     string           `json:"choice,omitempty"`
	Reason     string           `json:"reason,omitempty"`
}

func (s *Server) askPromptReviewError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "這輪評選目前無法使用。")
		return
	}
	s.storeFailure(w, err)
}

func (s *Server) requireAskPromptReviewer(w http.ResponseWriter, r *http.Request) (*auth.Session, bool) {
	w.Header().Set("Cache-Control", "no-store")
	session, ok := s.requireSession(w, r)
	if !ok {
		return nil, false
	}
	if session.Email == "" {
		s.writeError(w, http.StatusUnauthorized, messageUserSignIn)
		return nil, false
	}
	if s.store == nil {
		s.writeError(w, http.StatusServiceUnavailable, "評選暫時無法使用。")
		return nil, false
	}
	return session, true
}

func (s *Server) askPromptReviewList(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireAskPromptReviewer(w, r)
	if !ok {
		return
	}
	rows, err := s.store.AskPromptRounds(r.Context(), session.Email, askPromptDataset)
	if err != nil {
		s.askPromptReviewError(w, err)
		return
	}
	rounds := make([]askPromptReviewSummary, 0, len(rows))
	for _, round := range rows {
		rounds = append(rounds, askPromptReviewSummary{round.ID, round.CreatedAt, round.Votes})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rounds": rounds})
}

func (s *Server) askPromptReviewDetail(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireAskPromptReviewer(w, r)
	if !ok {
		return
	}
	ctx, id := r.Context(), r.PathValue("round_id")
	round, seed, err := s.store.AskPromptInvitation(ctx, id, session.Email)
	if err != nil {
		s.askPromptReviewError(w, err)
		return
	}
	if round.Dataset != askPromptDataset {
		s.askPromptReviewError(w, store.ErrNotFound)
		return
	}
	votes, err := s.store.AskPromptVotes(ctx, id, session.Email)
	if err != nil {
		s.askPromptReviewError(w, err)
		return
	}
	voteByCase := make(map[string]store.AskPromptVote, len(votes))
	for _, vote := range votes {
		voteByCase[vote.CaseID] = vote
	}
	contextByCase := make(map[string]askPromptCase, store.AskPromptDevCases)
	for _, c := range askPromptCasesFor(store.AskPromptDevelopment) {
		contextByCase[c.ID] = c
	}
	cases := make([]askPromptReviewCase, 0, len(round.Development))
	for _, pair := range round.Development {
		c := contextByCase[pair.CaseID]
		v := voteByCase[c.ID]
		first := store.AskPromptBaselineFirst(seed, c.ID)
		a, b := pair.Baseline.Answer, pair.Candidate.Answer
		if !first {
			a, b = b, a
		}
		choice := v.Choice
		if choice == "baseline" || choice == "candidate" {
			choice = "b"
			if (v.Choice == "baseline") == first {
				choice = "a"
			}
		}
		cases = append(cases, askPromptReviewCase{c.ID, c.Surface, c.Question, askSubtitleText(c.Cues), c.History, a, b, choice, v.Reason})
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "cases": cases})
}

func (s *Server) askPromptReviewVote(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireAskPromptReviewer(w, r)
	if !ok {
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		s.writeError(w, http.StatusForbidden, MessageCrossOrigin)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]), "application/json") {
		s.writeError(w, http.StatusUnsupportedMediaType, adminJSONMessage)
		return
	}
	body, ok := readJSONObject(w, r, 8192, true)
	if !ok {
		return
	}
	id, caseID := r.PathValue("round_id"), r.PathValue("case_id")
	choice, reason := textOf(body["choice"]), strings.TrimSpace(textOf(body["reason"]))
	if (choice != "a" && choice != "b" && choice != "tie") || utf8.RuneCountInString(reason) > 1000 {
		s.writeError(w, http.StatusBadRequest, "請選擇 A、B 或平手。理由最多 1000 字。")
		return
	}
	vote := store.AskPromptVote{CaseID: caseID, Choice: choice, Reason: reason}
	if err := s.store.SaveAskPromptVote(r.Context(), id, session.Email, askPromptDataset, vote); err != nil {
		s.askPromptReviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vote)
}

// StartAskPromptLearning runs one stage at a time. Draining lets the current
// lease finish, and a crashed lease is never replayed automatically.
func (s *Server) StartAskPromptLearning(parent context.Context, active bool) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	s.SetAskPromptLearningActive(active)
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if !s.askPromptLearningActive.Load() || s.store == nil {
					continue
				}
				round, err := s.store.ClaimAskPromptRound(ctx)
				if err == nil {
					s.runAskPromptRound(ctx, round)
				} else if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
					s.logger.Error("無法採納 Ask AI 評估", "error", err)
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (s *Server) SetAskPromptLearningActive(active bool) {
	s.askPromptLearningActive.Store(active)
}

func (s *Server) runAskPromptRound(parent context.Context, round store.AskPromptRound) {
	ctx, cancel := context.WithCancel(parent)
	lease := round
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if s.store.HeartbeatAskPromptRound(ctx, lease) != nil {
					cancel()
					return
				}
			}
		}
	}()
	status, message := "failed", "評估已中斷，已保留完成的結果。"
	defer func() {
		cancel()
		<-heartbeatDone
		if recovered := recover(); recovered != nil {
			s.logger.Error("Ask AI 評估意外中斷", "round", round.ID)
		}
		finish, stop := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
		defer stop()
		if err := s.store.FinishAskPromptRound(finish, round, status, message); err != nil {
			s.logger.Error("無法結束 Ask AI 評估", "round", round.ID, "error", err)
		}
	}()
	provider, fingerprint, err := s.askPromptProvider(ctx, nil)
	if err != nil || round.ProviderFingerprint != fingerprint || round.Dataset != askPromptDataset {
		message = "評估使用的聊天模型或題庫已變更。請建立新一輪。"
		return
	}
	if !account.IsFullAdmin(ctx, s.store, round.Actor) {
		message = "發起評估的帳號已無管理權限。"
		return
	}
	var previous *store.AskPromptRound
	if round.Phase == store.AskPromptDevelopment && round.ParentID != "" {
		value, err := s.store.AskPromptRound(ctx, round.ParentID)
		if err != nil {
			message = "無法讀取上一輪的開發結果。"
			return
		}
		previous = &value
	}
	err = evaluateAskPromptRound(&round, previous, func(messages []ai.Message) (map[string]any, error) {
		if !account.IsFullAdmin(ctx, s.store, lease.Actor) {
			return nil, errors.New("發起評估的帳號已無管理權限。")
		}
		resp, err := s.completeResponseWithAdmission(ctx, &usage.Context{Owner: lease.Actor, Operation: "ask_prompt_eval"},
			provider, messages, true, false, func() error { return s.store.ReserveAskPromptRequest(ctx, lease) })
		if err != nil {
			return nil, errors.New(usage.SafeError(err))
		}
		return resp, nil
	}, func() error {
		if err := s.store.CheckpointAskPromptRound(ctx, round); err != nil {
			return errors.New("無法儲存評估進度。")
		}
		return nil
	})
	if err != nil {
		if ctx.Err() == nil {
			message = err.Error()
		}
		return
	}
	status, message = "ready", ""
}
