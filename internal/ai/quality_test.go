package ai_test

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestRejectIntroducedRecurringClaim(t *testing.T) {
	rows := []map[string]any{{"start_ms": 12000, "source_text": "Last month we deployed 12,345 changes."}}
	f := func(s string) repairReply {
		return repairReplyOf(t, repairFields(map[string]any{"summary_original": s, "summary_zh": "上個月部署了 12,345 項變更。"}))
	}
	first := f("Last month we deployed 12,345 changes.")
	bad := f("We deploy 12,345 changes per month.")
	script := &repairScript{replies: []repairReply{first, bad, bad}}
	got, _ := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 1)
	if strings.Contains(got["summary_original"], "per month") || len(got) != 6 {
		t.Fatal(got)
	}
}

func TestReviewRepairsQuantityInIsolation(t *testing.T) {
	rows := []map[string]any{{"id": 1, "source_text": "There are 72 items.", ai.TranslationContextKey: map[string]string{"after": "Twelve remain."}}, {"id": 2, "source_text": "Twelve remain.", ai.TranslationContextKey: map[string]string{}}}
	draft := []map[string]any{{"id": 1, "text": "共有 72 項"}, {"id": 2, "text": "還有十二項"}}
	calls := 0
	reply := func(m []ai.Message, _ bool) (string, error) {
		calls++
		if calls == 1 {
			return `{"translations":[{"id":1,"text":"共有 12 項"},{"id":2,"text":"還剩十二項"}]}`, nil
		}
		if strings.Contains(m[1].Content.(string), "Twelve remain.") {
			t.Error("leaking context")
		}
		return `{"translations":[{"id":1,"text":"一共有 72 項"}]}`, nil
	}
	got, err := ai.ReviewTranslations(reply, rows, draft, nil, 1)
	if err != nil || calls != 2 || len(got) != 2 || got[0]["text"] != "一共有 72 項" || got[1]["text"] != "還剩十二項" {
		t.Fatal(got, err, calls)
	}
}

func TestTranscriptionAnchorChecks(t *testing.T) {
	for _, tc := range []struct {
		raw, after, updated string
		ok                  bool
	}{
		{"I mean, I mean that.", "I mean that.", "I mean, I mean that!", true},
		{"It is ready.", "We back up the database next.", "It is ready. We back up the database next.", false},
		{"There were 324.", "324 users arrived.", "There were 324, 324.", false},
		{"Call renderNextView.", "", "Call renderWrongView.", false},
		{"No, don't save it.", "", "No, don't save it!", true},
		{"保留 CPU 上的資料。", "保留 CPU 上的資料。", "保留 CPU 上的資料！", true},
	} {
		if got := ai.CorrectionIssue(tc.raw, "", tc.after, tc.updated, nil); (got == "") != tc.ok {
			t.Errorf("%q %s", tc.updated, got)
		}
	}
	if got := ai.CorrectionIssue("use libX", "", "", "Use libY.", []ai.GlossaryTerm{{Source: "libX", Target: "libY"}}); got != "" {
		t.Fatal(got)
	}
}
func TestTranslationQuantitiesAndTerms(t *testing.T) {
	for _, tc := range []struct {
		source, next string
		ok           bool
	}{
		{"There were 24,000 users.", "有 2.4 萬名使用者", true},
		{"In October we had 153 contributors.", "10 月有 153 名貢獻者", true},
		{"In October we had 153 contributors.", "十一月有 153 名貢獻者", false},
		{"It rose by 0.7%.", "增加 0.7", false},
		{"Only 0.7 percent.", "只有 0.7%", true},
		{"Last month there were 103 requests.", "每個月有 103 次請求", false},
		{"Call renderNextView.", "呼叫 renderNextView", true},
		{"Use the two CLIs and their APIs.", "使用這兩個 CLI 及其 API", true},
		{"in their work.", "我們用另外一套流程審查這些結果", false},
		{"Call renderNextView.", "呼叫 renderNext View", false},
		{"initEditor, renderNextView,", "initEditor 和 renderNextView，然後我們用這些方法解決問題", false},
		{"initEditor, renderNextView,", "initEditor 和 renderNextView", true},
		{"and trust the results.", "下一章節我們要討論軟體的自動化測試如何取得審查結果", false},
	} {
		if issue := ai.TranslationIssue(tc.source, tc.next, tc.next); (issue == "") != tc.ok {
			t.Errorf("%s %s", tc.next, issue)
		}
	}
	terms := ai.VideoTerms([]map[string]any{{"source_text": "firstWidget otherWidget"}, {"source_text": "firstWidget otherWidget"}}, []ai.GlossaryTerm{{Source: "firstWidget", Target: "自訂"}})
	if len(terms) != 2 || terms[0].Target != "自訂" || terms[1].Target != "otherWidget" {
		t.Fatal(terms)
	}
}
func TestReadingEvidenceRepair(t *testing.T) {
	rows := []map[string]any{{"start_ms": 0, "source_text": "We shipped 735 packages."}, {"start_ms": 65000, "source_text": "Two tests failed."}}
	full := func(t1, t2 string) repairReply {
		return repairReplyOf(t, repairFields(map[string]any{"summary_full_original": repairValidOriginal + "\n" + t1, "summary_full_zh": repairValidChinese + "\n" + t2}))
	}
	valid := "[00:00:00] 735\n[00:01:05]"
	for _, bad := range []string{"[00:00:00] 735", valid + " [00:04:00]", strings.Replace(valid, "735", "915", 1), strings.Replace(valid, "735", "", 1), valid + " “This sentence was never said.”"} {
		script := &repairScript{replies: []repairReply{full(bad, valid), full(valid, valid), full(valid, valid)}}
		var stats ai.ReadingStats
		assets, err := ai.GenerateReadingWithStats(script.complete, rows, nil, "[00:00:00] Packages\n[00:01:05] Results", 1, &stats)
		if err != nil || len(assets) != 6 || stats.Flagged != 1 || stats.Repaired != 1 || len(script.calls) != 3 {
			t.Fatal(bad, stats, err)
		}
	}
}

func TestCorrectionRepairUsesOnlyOriginalEvidence(t *testing.T) {
	evidence := map[int]ai.CorrectionEvidence{
		1: {Raw: "Stage 1.", StartMS: 20, EndMS: 2200, After: "Stage 2."},
		2: {Raw: "Stage 2.", StartMS: 2200, EndMS: 3900, Before: "Stage 1."},
	}
	req := ai.CorrectionRequest{Evidence: evidence, FollowingContext: "Later context"}
	got := []ai.CorrectionItem{{ID: 1, Text: "Stage 2."}, {ID: 2, Text: "Stage 2!"}}
	calls := 0
	reply := func(m []ai.Message, _ bool) (string, error) {
		calls++
		prompt := m[1].Content.(string)
		if !strings.Contains(prompt, "start_ms") || !strings.Contains(prompt, "2200") || strings.Contains(prompt, "Stage 2") || strings.Contains(prompt, "Later context") {
			t.Fatal(prompt)
		}
		return "{\"corrections\":[{\"id\":1,\"text\":\"Stage 1!\"}]}", nil
	}
	checked, stats := ai.CheckCorrections(reply, got, req, true)
	if calls != 1 || stats.Repaired != 1 || stats.Flagged != 1 || checked[1] != "Stage 1!" || checked[2] != "Stage 2!" {
		t.Fatal(calls, checked, stats)
	}
	checked, stats = ai.CheckCorrections(reply, got, req, false)
	if calls != 1 || stats.Flagged != 1 || len(checked) != 1 || checked[2] != "Stage 2!" {
		t.Fatal(calls, checked, stats)
	}
}

func TestMissingReviewRowDoesNotRollbackValidIDs(t *testing.T) {
	rows := []map[string]any{{"id": 1, "source_text": "Read the first file.", ai.TranslationContextKey: map[string]string{}}, {"id": 2, "source_text": "Read the second file.", ai.TranslationContextKey: map[string]string{}}}
	draft := []map[string]any{{"id": 1, "text": "第一份檔案"}, {"id": 2, "text": "第二份檔案"}}
	calls := 0
	reply := func(m []ai.Message, _ bool) (string, error) {
		calls++
		if calls == 1 {
			return `{"translations":[{"id":2,"text":"讀取第二份檔案"}]}`, nil
		}
		if strings.Contains(m[1].Content.(string), "second file") {
			t.Fatal("repeated a verified line")
		}
		return `{"translations":[{"id":1,"text":"讀取第一份檔案"}]}`, nil
	}
	got, err := ai.ReviewTranslations(reply, rows, draft, nil, 1)
	if err != nil || calls != 2 || len(got) != 2 || got[0]["text"] != "讀取第一份檔案" || got[1]["text"] != "讀取第二份檔案" {
		t.Fatal(got, err, calls)
	}
}

func TestTimedReadingNeedsSeekPointEvenWithoutChapterList(t *testing.T) {
	rows := []map[string]any{{"start_ms": 1000, "end_ms": 3200, "source_text": "Test early."}}
	for _, chapters := range []string{"", "[00:00:01] Setup"} {
		stamp := "\n[00:00:01]"
		valid := repairReplyOf(t, repairFields(map[string]any{
			"summary_full_original": repairValidOriginal + stamp, "summary_full_zh": repairValidChinese + stamp,
		}))
		bad := repairReplyOf(t, repairFields(map[string]any{"summary_full_zh": repairValidChinese + stamp}))
		script := &repairScript{replies: []repairReply{bad, valid, valid}}
		var stats ai.ReadingStats
		result, err := ai.GenerateReadingWithStats(script.complete, rows, nil, chapters, 1, &stats)
		if err != nil || stats.Repaired != 1 || stats.Completed != 1 || !strings.Contains(result["summary_full_original"], stamp) {
			t.Fatal(chapters, stats, err)
		}
	}
}
