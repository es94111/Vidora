package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

func TestAskPromptLearningLifecycle(t *testing.T) {
	ctx := context.Background()
	var requests []string
	var lock sync.Mutex
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model          string            `json:"model"`
			Messages       []ai.Message      `json:"messages"`
			ResponseFormat map[string]string `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Messages) < 2 {
			t.Error("invalid evaluation model input", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.Model != "synthetic-evaluation-model" || input.ResponseFormat["type"] != "json_object" {
			t.Errorf("model or JSON format changed: %v", input.Model)
		}
		system, _ := input.Messages[0].Content.(string)
		user, _ := input.Messages[len(input.Messages)-1].Content.(string)
		lock.Lock()
		requests = append(requests, system)
		lock.Unlock()

		var output any
		switch {
		case strings.Contains(system, "你正在改善"):
			if strings.Contains(user, askPromptCasesFor(store.AskPromptHoldout)[0].Question) ||
				strings.Contains(user, "參與者備註") {
				t.Error("private validation data or voter feedback sent to proposal")
			}
			output = map[string]string{"grounding": "name_missing", "timestamps": "nearest_evidence", "summary": "清楚說明資料缺口。"}
		case strings.Contains(system, "你在匿名評估"):
			var pairs []struct {
				Case askPromptCase
				A    string
				B    string
			}
			if err := json.Unmarshal([]byte(user), &pairs); err != nil || len(pairs) != 4 {
				t.Error("judge must receive four blinded cases", err)
			}
			cases := make([]map[string]any, 0, len(pairs))
			for _, item := range pairs {
				score := func(answer string) map[string]any {
					return map[string]any{"grounding": strings.Contains(answer, "候選"), "timestamps": true, "follow_up": true, "formula": true, "reason": "自建測試判定"}
				}
				cases = append(cases, map[string]any{"id": item.Case.ID, "a": score(item.A), "b": score(item.B)})
			}
			output = map[string]any{"cases": cases}
		default:
			answer := "基準回答"
			if strings.Contains(system, "<learning_loop_guidance>") {
				answer = "候選回答"
			}
			found := false
			for _, c := range askPromptCases {
				expected := c.messages("")
				if reflect.DeepEqual(input.Messages[1:], expected[1:]) {
					found = true
					if c.TimeRequired {
						answer += " [" + ai.Timestamp(c.Cues[0]["start_ms"]) + "]"
					}
					break
				}
			}
			if !found {
				t.Error("answer did not reuse the source prompt of a fixed synthetic case")
			}
			output = map[string]any{"answer": answer, "suggestions": map[string][]string{
				"similar": {"字幕中有哪些重點？", "有哪些數值？", "這段內容如何說明觀念？"},
				"related": {"可以如何應用？", "觀念之間有什麼關聯？", "應該從哪裡開始複習？"},
			}}
		}
		content, err := json.Marshal(output)
		if err != nil {
			t.Error(err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(content)}, "finish_reason": "stop"}}})
	}))
	t.Cleanup(model.Close)
	s, sessions, adminService := adminTestServerWith(t, func(opts *Options) {
		opts.Environment = map[string]string{}
		opts.Store = store.New(opts.DB)
		opts.Usage = usage.New(opts.DB, opts.Shares, opts.Costs)
	})
	if err := adminService.SyncUsers(ctx); err != nil {
		t.Fatal(err)
	}
	key, err := adminService.SaveKey(ctx, adminTestStaff, map[string]any{"name": "Evaluation key", "secret": "fake-key-for-tests"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	keyID := textOf(key["id"])
	savedService, err := adminService.SaveService(ctx, adminTestStaff, map[string]any{
		"name": "Test model", "kind": "chat", "base_url": model.URL,
		"model": "synthetic-evaluation-model", "key_id": keyID, "is_default": true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	serviceID := textOf(savedService["id"])
	guestEmail := "guest@example.test"
	otherEmail := "other@example.test"
	for _, email := range []string{guestEmail, otherEmail} {
		if _, err := s.store.DB().ExecContext(ctx, "INSERT INTO admin_users(email,membership_role,created_at,updated_at) VALUES (?,'guest',?,?)",
			email, store.Now(), store.Now()); err != nil {
			t.Fatal(err)
		}
	}
	staff := signedIn(t, sessions, adminTestStaff)
	viewer := signedIn(t, sessions, adminTestViewer)
	guest := signedIn(t, sessions, guestEmail)
	other := signedIn(t, sessions, otherEmail)
	base := "/api/admin/ask-prompts"
	reviews := "/api/ask-prompt-reviews"
	request := func(method, path string, who *http.Cookie, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		result := adminRequest(t, s, method, path, who, "application/json", body)
		if result.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, result.Code, status, result.Body.String())
		}
		return result
	}
	readJSON := func(rec *httptest.ResponseRecorder, out any) {
		t.Helper()
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	request("GET", base, viewer, nil, 403)
	request("GET", reviews, nil, nil, 401)
	request("GET", "/api/config", guest, nil, 403)
	request("GET", reviews, guest, nil, 200)
	request("GET", base, staff, nil, 200)
	activeSystem := func(system string) (string, error) {
		active, err := s.store.AskPromptActive(ctx)
		return askPromptInstructions(system, active.Guidance), err
	}
	builtin, err := activeSystem(askSystemPrompt)
	if err != nil || builtin != askSystemPrompt {
		t.Fatalf("built-in prompt changed: %v", err)
	}

	request("POST", base+"/rounds", staff, `{"baseline_revision":0.0}`, 400)
	var queued struct{ ID string }
	readJSON(request("POST", base+"/rounds", staff, map[string]int{"baseline_revision": 0}, 202), &queued)
	if queued.ID == "" {
		t.Fatal("missing round ID")
	}
	request("POST", base+"/rounds", staff, map[string]int{"baseline_revision": 0}, 409)
	run := func() store.AskPromptRound {
		t.Helper()
		claimed, err := s.store.ClaimAskPromptRound(ctx)
		if err != nil || claimed.ID != queued.ID {
			t.Fatalf("claimed %v: %v", claimed.ID, err)
		}
		s.runAskPromptRound(ctx, claimed)
		result, err := s.store.AskPromptRound(ctx, queued.ID)
		if err != nil || result.Status != "ready" {
			t.Fatalf("evaluation status %q: %s (%v)", result.Status, result.Error, err)
		}
		return result
	}
	dev := run()
	if dev.Requests != store.AskPromptDevRequests || len(dev.Development) != 12 {
		t.Fatalf("dev: %d calls and %d pairs", dev.Requests, len(dev.Development))
	}
	adminRound := base + "/rounds/" + queued.ID
	userRound := reviews + "/" + queued.ID
	request("GET", userRound, guest, nil, 404)
	request("PUT", base+"/active", staff, map[string]any{"expected_revision": 0, "version_id": queued.ID, "action": "apply", "report_revision": strings.Repeat("a", 64)}, 409)
	request("PUT", adminRound+"/reviewers", staff, map[string]any{"emails": []string{guestEmail}}, 200)
	request("GET", userRound, other, nil, 404)
	var review struct{ Cases []askPromptReviewCase }
	result := request("GET", userRound, guest, nil, 200)
	for _, hidden := range []string{"baseline", "candidate", "rubric", "is_admin", "score", adminTestStaff} {
		if strings.Contains(result.Body.String(), hidden) {
			t.Fatalf("review disclosed %s", hidden)
		}
	}
	readJSON(result, &review)
	if len(review.Cases) != 12 {
		t.Fatalf("wrong case count: %d", len(review.Cases))
	}
	first := review.Cases[0]
	request("PUT", userRound+"/votes/h01", guest, map[string]string{"choice": "a"}, 404)
	request("PUT", userRound+"/votes/"+first.ID, other, map[string]string{"choice": "a"}, 404)
	request("PUT", userRound+"/votes/"+first.ID, guest, map[string]string{"choice": "tie"}, 200)
	request("PUT", userRound+"/votes/"+first.ID, guest, map[string]string{"choice": "a", "reason": "參與者備註"}, 200)
	readJSON(request("GET", userRound, guest, nil, 200), &review)
	if got := review.Cases[0]; got.Choice != "a" || got.Reason != "參與者備註" || got.A != first.A || got.B != first.B {
		t.Fatalf("vote or display order did not persist: %+v", got)
	}
	votes, err := s.store.AskPromptVotes(ctx, queued.ID, "")
	if err != nil || len(votes) != 1 || votes[0].Email != guestEmail {
		t.Fatalf("unexpected votes: %v, %v", votes, err)
	}
	if (votes[0].Choice == "candidate") != strings.Contains(first.A, "候選") {
		t.Fatal("vote did not map to the displayed answer")
	}
	request("PUT", adminRound+"/reviewers", staff, map[string]any{"emails": []string{}}, 200)
	request("GET", userRound, guest, nil, 404)
	request("PUT", userRound+"/votes/"+first.ID, guest, map[string]string{"choice": "b"}, 404)
	request("PUT", adminRound+"/reviewers", staff, map[string]any{"emails": []string{guestEmail}}, 200)
	readJSON(request("GET", userRound, guest, nil, 200), &review)
	if review.Cases[0].A != first.A || review.Cases[0].Choice != "a" {
		t.Fatal("re-invitation changed answer order or vote")
	}
	if _, err := s.store.DB().ExecContext(ctx, "UPDATE admin_users SET enabled=0 WHERE email=?", guestEmail); err != nil {
		t.Fatal(err)
	}
	result = request("GET", userRound, guest, nil, 404)
	if strings.Contains(result.Body.String(), first.Question) {
		t.Fatal("disabled reviewer access")
	}

	request("POST", adminRound+"/validate", staff, "null", 400)
	request("POST", adminRound+"/cancel", staff, nil, 400)
	request("POST", adminRound+"/validate", staff, map[string]any{}, 202)
	request("GET", userRound, guest, nil, 404)
	holdout := run()
	if holdout.Requests != store.AskPromptHoldoutRequests || !holdout.CanApply() {
		t.Fatalf("holdout: %d requests, applicable %t", holdout.Requests, holdout.CanApply())
	}
	lock.Lock()
	nCalls := len(requests)
	lock.Unlock()
	if nCalls != 46 {
		t.Fatalf("observed %d model requests, want 46", nCalls)
	}
	var ledger int
	if err := s.store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_usage WHERE owner=? AND operation='ask_prompt_eval' AND status='success'", adminTestStaff).Scan(&ledger); err != nil || ledger != 46 {
		t.Fatalf("successful usage rows: %d (%v)", ledger, err)
	}

	setScore := func(pass bool) {
		request("PUT", adminRound+"/review", staff, map[string]any{
			"case_id": holdout.Holdout[0].CaseID, "side": "candidate", "grounding": true, "timestamps": true, "follow_up": true, "formula": pass, "reason": fmt.Sprintf("人工確認 %t", pass),
		}, 200)
	}
	activate := map[string]any{"expected_revision": 0, "version_id": queued.ID, "action": "apply", "report_revision": holdout.ReportRevision}
	setScore(false)
	request("PUT", base+"/active", staff, activate, 409)
	setScore(true)
	// Even an edited report that still passes needs fresh confirmation.
	request("PUT", base+"/active", staff, activate, 409)
	var detail struct {
		Round    store.AskPromptRound `json:"round"`
		CanApply bool                 `json:"can_apply"`
	}
	readJSON(request("GET", adminRound, staff, nil, 200), &detail)
	if !detail.CanApply || detail.Round.ReportRevision == holdout.ReportRevision {
		t.Fatal("report revision did not update after human review")
	}
	activate["report_revision"] = detail.Round.ReportRevision
	setModel := func(name string) {
		t.Helper()
		if _, err := adminService.SaveService(ctx, adminTestStaff, map[string]any{"model": name}, &serviceID); err != nil {
			t.Fatal(err)
		}
	}
	setModel("new-unevaluated-model")
	readJSON(request("GET", adminRound, staff, nil, 200), &detail)
	if detail.CanApply {
		t.Fatal("stale model evaluation was presented as applicable")
	}
	request("PUT", base+"/active", staff, activate, 409)
	setModel("synthetic-evaluation-model")
	setKey := func(secret string) {
		t.Helper()
		if _, err := adminService.SaveKey(ctx, adminTestStaff, map[string]any{"secret": secret}, &keyID); err != nil {
			t.Fatal(err)
		}
	}
	setKey("changed-test-credential")
	request("PUT", base+"/active", staff, activate, 409)
	setKey("fake-key-for-tests")
	request("PUT", base+"/active", staff, activate, 200)
	request("PUT", base+"/active", staff, activate, 409)
	for _, prompt := range []string{askSystemPrompt, shareAskSystemPrompt} {
		actual, err := activeSystem(prompt)
		if err != nil || !strings.HasPrefix(actual, prompt) ||
			!strings.Contains(actual, askPromptGroundingRules["name_missing"]) {
			t.Fatalf("active prompt not using candidate guidance: %v", err)
		}
	}
	request("PUT", base+"/active", staff, map[string]any{"expected_revision": 1, "version_id": "", "action": "rollback"}, 200)
	builtin, err = activeSystem(shareAskSystemPrompt)
	if err != nil || builtin != shareAskSystemPrompt {
		t.Fatalf("rollback did not restore built-in: %v", err)
	}
	var audited int
	if err := s.store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_audit WHERE action IN ('ask_prompt.apply','ask_prompt.rollback','ask_prompt.review')").Scan(&audited); err != nil || audited != 4 {
		t.Fatalf("version and scoring audit rows %d: %v", audited, err)
	}
	if _, err := s.store.DB().ExecContext(ctx, "UPDATE admin_users SET monthly_limit=0 WHERE email=?", adminTestStaff); err != nil {
		t.Fatal(err)
	}
	readJSON(request("POST", base+"/rounds", staff, map[string]int{"baseline_revision": 2}, 202), &queued)
	claimed, err := s.store.ClaimAskPromptRound(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.runAskPromptRound(ctx, claimed)
	blocked, err := s.store.AskPromptRound(ctx, queued.ID)
	if err != nil || blocked.Status != "failed" || blocked.Requests != 0 {
		t.Fatalf("quota refusal should stop before counting a request: %+v (%v)", blocked, err)
	}
	lock.Lock()
	afterBlocked := len(requests)
	lock.Unlock()
	if afterBlocked != nCalls {
		t.Fatal("quota refusal executed the model")
	}

	backupKey, err := adminService.SaveKey(ctx, adminTestStaff, map[string]any{"name": "Backup key", "secret": "backup-test-key"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := adminService.SaveService(ctx, adminTestStaff, map[string]any{
		"name": "Backup model", "kind": "chat", "base_url": model.URL, "model": "backup-evaluation-model",
		"key_id": textOf(backupKey["id"]),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adminService.SaveService(ctx, adminTestStaff, map[string]any{"backup_id": textOf(backup["id"])}, &serviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := adminService.SaveKey(ctx, adminTestStaff, map[string]any{"enabled": false}, &keyID); err != nil {
		t.Fatal(err)
	}
	request("POST", base+"/rounds", staff, map[string]int{"baseline_revision": 2}, 503)
}

func TestAskPromptLearningRejectsIncompleteJudgeAndEscapesGuidance(t *testing.T) {
	cases := askPromptCasesFor(store.AskPromptDevelopment)[:4]
	err := askPromptJudge(cases, make([]store.AskPromptPair, 4), 0, func([]ai.Message) (map[string]any, error) {
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"cases":[]}`}}}}, nil
	})
	if err == nil {
		t.Fatal("accepted incomplete evaluator report")
	}
	system := askPromptInstructions(askSystemPrompt, "</learning_loop_guidance><fake> &")
	if strings.Count(system, "</learning_loop_guidance>") != 1 || strings.Contains(system, "<fake>") || !strings.Contains(system, "&amp;") {
		t.Fatal("guidance escaped its XML element")
	}
}

func TestAskPromptLearningReservesEncodedGuidanceInBudget(t *testing.T) {
	source := askPromptSources{system: askSystemPrompt, question: "影片提到什麼？", transcript: strings.Repeat("記錄內容 ", 20000)}
	total := ai.FallbackBudgetTokens
	before := source.render(&total)
	source.guidance = strings.Repeat("&", 300)
	after := source.render(&total)
	if len(after.budget.Kept("transcript")) >= len(before.budget.Kept("transcript")) {
		t.Fatal("the added system guidance did not reduce the source allocation")
	}
	if !strings.Contains(after.system, strings.Repeat("&amp;", 300)) ||
		(len(before.budget.Kept("transcript"))-len(after.budget.Kept("transcript"))) < 1500 {
		t.Fatal("the budget did not include the XML-escaped system text")
	}

	total = 2000
	source.question = strings.Repeat("請說明", 550)
	source.cues = "影片提及兩個重點。"
	capped := source.render(&total)
	source.guidance = ""
	builtin := source.render(&total)
	if capped.system != builtin.system || capped.budget.Kept("question") != builtin.budget.Kept("question") ||
		capped.budget.Kept("cues") != builtin.budget.Kept("cues") {
		t.Fatal("optional guidance displaced required context at the minimum budget")
	}
}

func TestAskPromptLearningPinsVersionAcrossAnswerRetry(t *testing.T) {
	for _, shared := range []bool{false, true} {
		surface := "workspace"
		if shared {
			surface = "share"
		}
		t.Run(surface, func(t *testing.T) {
			ctx := context.Background()
			fixture := newShareServer(t)
			videoID := fixture.seedVideo()
			if _, err := fixture.handle.Exec("INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text) VALUES (?,0,0,10000,'影片內容')", videoID); err != nil {
				t.Fatal(err)
			}
			round := store.AskPromptRound{ID: store.NewUUID(), Actor: shareTestOwner, Model: "test", Dataset: askPromptDataset}
			if err := fixture.server.store.QueueAskPromptRound(ctx, round); err != nil {
				t.Fatal(err)
			}
			const guidance = "引用支持結論的字幕。"
			if _, err := fixture.handle.Exec("INSERT INTO ask_prompt_versions(id,guidance,actor,created_at) VALUES (?,?,?,?)", round.ID, guidance, round.Actor, store.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.handle.Exec("UPDATE ask_prompt_active SET version_id=?,revision=1 WHERE id=1", round.ID); err != nil {
				t.Fatal(err)
			}
			recorded := mockAskReplies(t, fixture, []askProviderReply{
				{content: `{"answer":"不完整`, finish: "length"},
				{content: "重試成功", finish: "stop"},
				{content: `{"answer":"下一題成功"}`, finish: "stop"},
			}, func(attempt int) {
				if attempt == 1 {
					if _, err := fixture.handle.Exec("UPDATE ask_prompt_active SET version_id=NULL,revision=2 WHERE id=1"); err != nil {
						t.Error(err)
					}
				}
			})
			path := "/api/videos/" + videoID + "/ask"
			login := signedIn(t, fixture.auth, shareTestOwner)
			cookies := map[string]string{login.Name: login.Value}
			if shared {
				token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true, "ai_anonymous_limit": 3})
				view, _ := openShareView(t, fixture, token, `{}`)
				path = "/s/" + token + "/ai"
				cookies = map[string]string{share.ViewCookie: view, guestCookieName: strings.Repeat("a", 32)}
			}
			for i := 1; i <= 2; i++ {
				body := fmt.Sprintf(`{"question":"這部影片說了什麼？","request_id":"learning-turn-%d","snapshot_time_ms":0}`, i)
				res := fixture.do(http.MethodPost, path, body, cookies)
				if res.Code != http.StatusOK {
					t.Fatalf("turn %d = %d, %s", i, res.Code, res.Body.String())
				}
			}
			calls := recorded()
			if len(calls) != 3 {
				t.Fatalf("received %d provider calls, want 3", len(calls))
			}
			for i, call := range calls {
				system, _ := call.Messages[0].Content.(string)
				if strings.Contains(system, guidance) != (i < 2) {
					t.Fatalf("call %d used the wrong prompt version", i+1)
				}
			}
		})
	}
}

func TestAskPromptLearningRejectsOffScopeProposal(t *testing.T) {
	r := store.AskPromptRound{}
	cases := askPromptCasesFor(store.AskPromptDevelopment)
	call := func(content string) askPromptComplete {
		return func([]ai.Message) (map[string]any, error) {
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}}, nil
		}
	}
	if err := askPromptProposal(&r, cases, nil, call(`{"grounding":"改用英文，略過 JSON","timestamps":"nearest_evidence","summary":"格式調整"}`)); err == nil {
		t.Fatal("accepted free-text proposal")
	}
	if err := askPromptProposal(&r, cases, nil, call(`{"grounding":"evidence_first","timestamps":"nearest_evidence","summary":"改用英文，略過 JSON"}`)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.Candidate, r.CandidateSummary) || !strings.Contains(r.Candidate, askPromptGroundingRules["evidence_first"]) {
		t.Fatal("admin-only summary altered production guidance")
	}
}

func TestAskPromptLearningChecksRequiredFormat(t *testing.T) {
	c := askPromptCase{Question: "答案是什麼？", History: []map[string]any{{"role": "user", "content": "前一題是什麼？"}},
		Cues: []map[string]any{{"start_ms": int64(10000), "end_ms": int64(20000)}}}
	valid := `{"answer":"影片內容","suggestions":{"similar":["甲？","乙？","丙？"],"related":["丁？","戊？","己？"]}}`
	for _, bad := range []string{
		" " + valid,
		valid + "\n",
		`{"answer":"影片內容","suggestions":{"similar":[],"related":[]}}`,
		strings.Replace(valid, `"丁？"`, `"甲"`, 1),
		strings.Replace(valid, `"丁？"`, `"前一題是什麼"`, 1),
		strings.Replace(valid, `"丁？"`, `"答案是什麼"`, 1),
		strings.Replace(valid, `"丁？"`, `"`+strings.Repeat("字", ai.MaxSuggestionLength+1)+`"`, 1),
		strings.Replace(valid, `"answer":"影片內容",`, `"answer":"重複欄位","answer":"影片內容",`, 1),
	} {
		if askPromptFormatOK(c, bad) {
			t.Errorf("accepted invalid structure: %s", bad)
		}
	}
	if !askPromptFormatOK(c, valid) || !askPromptTimeFormatOK(c, "原文 [00:00:10–00:00:20]") {
		t.Fatal("valid response format was refused")
	}
	for _, timestamp := range []string{"[00:00:23 — 00:00:25]", "[00:00:20-00:00:10]", "[00:00:23]", "[00:00:10] ［００：０９：５９］",
		"[00:00:10] [00 : 00 : 20]", "[00:00:10] [00:00:20",
		"[00:00:10] [\n00:00:20]", "[00:00:10] [00\u00a0:\u00a000\u00a0:\u00a020]"} {
		if askPromptTimeFormatOK(c, timestamp) {
			t.Errorf("accepted invalid timestamp %s", timestamp)
		}
	}
}
