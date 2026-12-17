package ai_test

import (
	"context"
	"errors"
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
		{"Use 120 kilograms.", "用 120 千克。", true},
		{"Use 120 liters.", "用 120 公斤。", false},
		{"It weighs 12 kg.", "重量是 12。", false},
		{"It weighs 12 kg.", "重 12 公斤。", true},
		{"It lasts 12 ms.", "需要 12 毫秒。", true},
		{"Allow 12 seconds and 12 minutes.", "預留 12 秒與 12 秒。", false},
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
		if issue := ai.TranslationIssue(tc.source, tc.next, tc.next, nil); (issue == "") != tc.ok {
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
		return repairReplyOf(t, repairFields(map[string]any{"summary_full_original": strings.Replace(repairValidOriginal, "- Setup", t1, 1), "summary_full_zh": strings.Replace(repairValidChinese, "- 設定", t2, 1)}))
	}
	valid := "[00:00:00] 735 packages\n[00:01:05] Tests"
	for _, bad := range []string{"[00:00:00] 735", valid + " [00:04:00]", valid + "\n[00:1] bad time", valid + "\n[XX:YY] draft", valid + "\n[00:70", "[00:00:00] 待補\n[00:01:05] 稍後", "[00:00:00] 735 X\n[00:01:05] X", strings.Replace(valid, "735", "915", 1), strings.Replace(valid, "735", "", 1), valid + " “This sentence was never said.”"} {
		script := &repairScript{replies: []repairReply{full(bad, valid), full(valid, valid), full(valid, valid)}}
		var stats ai.ReadingStats
		assets, err := ai.GenerateReadingWithStats(script.complete, rows, nil, "[00:00:00] Packages\n[00:01:05] Results", 1, &stats)
		if err != nil || len(assets) != 6 || stats.Flagged == 0 || stats.Repaired != stats.Flagged || len(script.calls) != 3 {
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
		stamp := "[00:00:01] Setup"
		valid := repairReplyOf(t, repairFields(map[string]any{
			"summary_full_original": strings.Replace(repairValidOriginal, "- Setup", stamp, 1), "summary_full_zh": strings.Replace(repairValidChinese, "- 設定", stamp, 1),
		}))
		bad := repairReplyOf(t, repairFields(map[string]any{"summary_full_zh": strings.Replace(repairValidChinese, "- 設定", stamp, 1)}))
		script := &repairScript{replies: []repairReply{bad, valid, valid}}
		var stats ai.ReadingStats
		result, err := ai.GenerateReadingWithStats(script.complete, rows, nil, chapters, 1, &stats)
		if err != nil || stats.Repaired != 1 || stats.Completed != 1 || !strings.Contains(result["summary_full_original"], stamp) {
			t.Fatal(chapters, stats, err)
		}
	}
}

func TestProofRepairLeavesOtherFieldsAlone(t *testing.T) {
	rows := []map[string]any{{"start_ms": 0, "source_text": "Last month we packed 812 boxes."}}
	bad := repairReplyOf(t, repairFields(map[string]any{"summary_original": "We pack 812 boxes every month.", "intro_zh": "如何整理包裹？"}))
	good := repairReplyOf(t, repairFields(map[string]any{"summary_original": "Last month we packed 812 boxes.", "intro_zh": "完全不相干的新內容"}))
	script := &repairScript{replies: []repairReply{bad, good, {err: errors.New("review stopped")}}}
	got, _ := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 1)
	if got["intro_zh"] != "如何整理包裹？" || got["summary_original"] != "Last month we packed 812 boxes." {
		t.Fatalf("repair overwrote a valid field: %v", got)
	}
}

func TestRejectUnsupportedUnitsAndEmptyChapterMarkers(t *testing.T) {
	rows := []map[string]any{{"start_ms": 0, "end_ms": 60000, "source_text": "Fill the tank with 120 liters at a ratio of 1:02."}, {"start_ms": 60000, "end_ms": 80000, "source_text": "Drain the tank."}}
	for _, tc := range []struct {
		chapters, en, zh string
		ok               bool
	}{
		{"", "Ratio 1:02.", "比例 1:02。", false},
		{"[00:00:00] Initial\n[00:01:00] Next", "[00:00:00] TODO\n[00:01:00] TBD", "[00:00:00] 待補\n[00:01:00] 稍後", false},
		{"", "[00:00:00] 120 kilograms", "[00:00:00] 120 公斤", false},
		{"", "[00:00:00] 120 liters at 1:02", "[00:00:00] 120 公升，比例 1:02", true},
		{"[00:00:00] Initial\n[00:01:00] Next", "[00:00:00] [00:01:00] Fill.", "[00:00:00] [00:01:00] 裝滿。", false},
		{"[00:00:00] Initial\n[00:01:00] Next", "[00:00:00] Fill.\n[00:01:00] Drain.", "[00:00:00] 裝滿。\n[00:01:00] 排空。", true},
	} {
		full := repairReplyOf(t, repairFields(map[string]any{"summary_full_original": strings.Replace(repairValidOriginal, "## Chapter highlights", "## Chapter highlights\n"+tc.en, 1), "summary_full_zh": strings.Replace(repairValidChinese, "## 章節重點", "## 章節重點\n"+tc.zh, 1)}))
		script := &repairScript{replies: []repairReply{full}}
		_, err := ai.GenerateReviewedAssets(script.complete, rows, nil, tc.chapters, 0)
		if (err == nil) != tc.ok {
			t.Errorf("%q: %v", tc.en, err)
		}
	}
}

func TestFigureAttribution(t *testing.T) {
	rows := []map[string]any{{"start_ms": 0, "source_text": "Alice sold 300 books. Bob sold 500 books."}}
	for line, want := range map[string]bool{
		"Alice sold 500 books.":                     false,
		"Bob 賣出 300 本。":                             false,
		"Bob 賣出 500 本。":                             true,
		"Alice sold 300 books. Bob sold 500 books.": true,
		"Bob sold 500 and Alice sold 300.":          true,
		"Alice sold 500 books. Bob sold 300 books.": false,
		"Alice 賣出 500 本，Bob 賣出 300 本。":              false,
		"They sold 12 books.":                       false,
	} {
		draft := repairFields(map[string]any{"summary_original": line})
		script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
		_, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 0)
		if (err == nil) != want || len(script.calls) != 1 {
			t.Errorf("claim %q: %v, calls %d", line, err, len(script.calls))
		}
	}
}

func TestReadingFailureRecordsSafeReason(t *testing.T) {
	for _, r := range []repairReply{{err: errors.New("private details")}, {body: "private reply"}} {
		script := &repairScript{replies: []repairReply{repairReplyOf(t, repairFields(nil)), r, r}}
		var stats ai.ReadingStats
		assets, err := ai.GenerateReadingWithStats(script.complete, repairSegments(), nil, "", 2, &stats)
		if len(assets) != 6 || err == nil || stats.Completed != 0 || len(script.calls) != 3 || stats.Reason == "" || strings.Contains(stats.Reason, "private") {
			t.Fatalf("missing safe diagnosis: %v", stats)
		}
	}
}

func TestLegacyReadingStillWarnsWithoutAddingCalls(t *testing.T) {
	draft := repairFields(map[string]any{"summary_original": "We sold 100 books."})
	script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
	var stats ai.ReadingStats
	got, err := ai.GenerateLegacyReading(script.complete, repairSegments(), nil, "", &stats)
	if err != nil || len(got) != 6 || stats.Completed != 0 || stats.Flagged != 1 || stats.Reason == "" || len(script.calls) != 1 {
		t.Fatal(err, stats, len(script.calls))
	}
}

func TestReadingNumbersAndChapterBoundaries(t *testing.T) {
	rows := []map[string]any{
		{"start_ms": 1000, "end_ms": 2500, "source_text": "We planned 3 projects."},
		{"start_ms": 20000, "end_ms": 24000, "source_text": "We closed 3 projects."},
	}
	full := func(intro string) repairReply {
		return repairReplyOf(t, repairFields(map[string]any{
			"intro_zh":              intro,
			"summary_full_original": strings.Replace(repairValidOriginal, "- Setup", "[00:00:20] Projects\n10. Close the projects.", 1),
			"summary_full_zh":       strings.Replace(repairValidChinese, "- 設定", "[00:00:20] 專案\n- 結案。", 1),
		}))
	}
	for _, tc := range []struct {
		intro, chapters string
		ok              bool
	}{
		{"完成 3 個專案。", "[00:00:20] Projects", true},
		{"完成 7 個專案。", "[00:00:20] Projects", false},
		{"完成 3 個專案。", "[00:00:10] Silent\n[00:00:20] Projects", true},
	} {
		script := &repairScript{replies: []repairReply{full(tc.intro)}}
		_, err := ai.GenerateReviewedAssets(script.complete, rows, nil, tc.chapters, 0)
		if (err == nil) != tc.ok {
			t.Errorf("case %v: %v", tc, err)
		}
	}
}

func TestOneRepairPerChunkReview(t *testing.T) {
	rows := repairSegments()
	for _, row := range rows {
		row["source_text"] = row["source_text"].(string) + strings.Repeat("!", ai.TranscriptBudget/2)
	}
	point := repairReplyOf(t, map[string]any{"points": []string{"test"}})
	draft := repairReplyOf(t, repairFields(nil))
	revised := repairReplyOf(t, map[string]any{"points": []string{"updated"}})
	script := &repairScript{replies: []repairReply{point, point, draft, {body: "bad"}, {body: "bad"}, revised, draft}}
	var stats ai.ReadingStats
	assets, err := ai.GenerateReadingWithStats(script.complete, rows, nil, "", 1, &stats)
	if err == nil || len(assets) != 6 || len(script.calls) != 7 || stats.Completed != 0 || stats.Reason == "" {
		t.Fatal(err, len(assets), len(script.calls), stats)
	}
	if prompt := script.calls[6].messages[1].Content.(string); !strings.Contains(prompt, "test") || !strings.Contains(prompt, "updated") {
		t.Fatal("expected the retained first part and the revised second part")
	}
	failed := repairReply{err: errors.New("private")}
	script = &repairScript{replies: []repairReply{point, point, draft, failed, failed, failed}}
	assets, err = ai.GenerateReadingWithStats(script.complete, rows, nil, "", 1, &stats)
	if err == nil || len(assets) != 6 || !strings.Contains(stats.Reason, "分段模型呼叫失敗") || !strings.Contains(stats.Reason, "2 段") || !strings.Contains(stats.Reason, "複審模型呼叫失敗") || strings.Contains(stats.Reason, "private") {
		t.Fatalf("missing part count or later failure: %v", stats)
	}
	for _, stop := range []error{context.Canceled, context.DeadlineExceeded} {
		script = &repairScript{replies: []repairReply{point, point, draft, {err: stop}}}
		assets, err = ai.GenerateReadingWithStats(script.complete, rows, nil, "", 2, &stats)
		if !errors.Is(err, stop) || len(assets) != 6 || len(script.calls) != 4 || !strings.Contains(stats.Reason, "中止") || strings.Contains(stats.Reason, "0 段") {
			t.Fatalf("unexpected interrupted review: %v %v", stats, err)
		}
	}
	empty := repairReply{body: "{}"}
	script = &repairScript{replies: []repairReply{point, point, draft, empty, empty, point, draft}}
	_, err = ai.GenerateReadingWithStats(script.complete, rows, nil, "", 1, &stats)
	if err == nil || !strings.Contains(stats.Reason, "沒有可用重點") {
		t.Fatalf("expected an empty part diagnosis: %v", stats)
	}
}

func TestReadingSourceQuote(t *testing.T) {
	rows := repairSegments()
	rows[0]["source_text"] = "We read this quote aloud. We arrived long ago."
	for _, tc := range []struct {
		line string
		ok   bool
	}{
		{"- 00:01：We read this quote aloud.", true},
		{"- 00:01：These words were never spoken.", false},
		{"- [00:01] These words were never spoken.", false},
		{"- These words were never spoken.", false},
		{"- Go now.", false},
		{"- Go.", false},
		{"- Long ago.", true},
		{"- 00:01：Go now.", false},
		{"- We read.", true},
		{repairNoQuoteEN, true},
	} {
		draft := repairFields(map[string]any{"summary_full_original": strings.Replace(repairValidOriginal, repairNoQuoteEN, tc.line, 1)})
		script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
		_, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 0)
		if (err == nil) != tc.ok {
			t.Errorf("quote %v: %v", tc, err)
		}
	}
}

func TestReadingSpanningCue(t *testing.T) {
	rows := []map[string]any{{"start_ms": 19000, "end_ms": 25000, "source_text": "Planning and closing projects."}}
	for _, both := range []bool{false, true} {
		en, zh := "[00:00:10] Planning", "[00:00:10] 規劃"
		if both {
			en += "\n[00:00:20] Closing"
			zh += "\n[00:00:20] 結案"
		}
		draft := repairFields(map[string]any{
			"summary_full_original": strings.Replace(repairValidOriginal, "- Setup", en, 1),
			"summary_full_zh":       strings.Replace(repairValidChinese, "- 設定", zh, 1),
		})
		script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
		_, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "[00:00:10] Planning\n[00:00:20] Closing", 0)
		if (err == nil) != both {
			t.Errorf("both %v: %v", both, err)
		}
	}
}

func TestReadingNumeralForms(t *testing.T) {
	for _, tc := range []struct {
		source, en, zh string
		ok             bool
	}{
		{"We sold three books.", "three books", "賣出 3 本書", true},
		{"We sold 3 books.", "3 books", "賣出三本書", true},
		{"We sold 3 books.", "3 books", "賣出四本書", false},
		{"We sold three books.", "7 books", "賣出 7 本書", false},
		{"We sold three thousand books.", "3 books", "賣出 3 本書", false},
		{"賣出三千本書。", "3 books", "賣出 3 本書", false},
		{"We sold 3 books.", "100. Books", "售書", true},
		{"This is a lesson.", "A lesson", "一個教訓", true},
		{"We waited three minutes.", "3 minutes", "等了三分鐘", true},
		{"We waited twenty three minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited twenty‑three minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited twenty - three minutes.", "23 minutes", "等了 23 分鐘", true},
		{"We waited twenty - three minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited twenty ‑ three minutes.", "23 minutes", "等了 23 分鐘", true},
		{"We waited one hundred and\nthree minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited one hundred and\nThree minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited one hundred\nthree minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited One Hundred\nThree Minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited one hundred\nThree minutes.", "3 minutes", "等了 3 分鐘", false},
		{"We waited one hundred\nThree minutes to complete the job.", "3 minutes", "等了 3 分鐘", false},
		{"We waited one hundred and\nThree minutes later, we stopped.", "3 minutes", "等了 3 分鐘", false},
		{"We waited one point\nThree minutes.", "3 minutes", "等了 3 分鐘", false},
		{"The queue reached one hundred\nThree minutes later, it cleared.", "3 minutes later", "3 分鐘後", true},
		{"The queue reached one hundred\nThree minutes passed before it cleared.", "3 minutes passed", "過了 3 分鐘", true},
		{"The queue reached one hundred\nThree people left.", "3 people left", "有 3 人離開", true},
		{"The queue reached one hundred\nThree people left, and no one else did.", "3 people left", "有 3 人離開", true},
		{"The queue reached one hundred\nThree people left, then came back five minutes later.", "3 people left", "有 3 人離開", true},
		{"The queue reached one hundred\nThree people left, leaving their badges behind.", "3 people left", "有 3 人離開", true},
		{"The rescue team reached one hundred\nThree people left, of whom twenty were injured.", "3 people left", "剩下 3 人", false},
		{"The rescue team reached one hundred\nThree people left, twenty of whom were injured.", "3 people left", "剩下 3 人", false},
		{"The total reached one hundred\nThree seats left because the balcony was closed, of which twenty were accessible.", "3 seats left", "剩下 3 個座位", false},
		{"The queue reached one hundred\nThree people left because their shift ended.", "3 people left", "有 3 人離開", true},
		{"Attendance rose to two hundred\nFour people left early.", "4 people left", "有 4 人提早離開", true},
		{"There were one hundred\nThree people left.", "3 people left", "剩下 3 人", false},
		{"There were one hundred\nThree people left because the ferry was cancelled.", "3 people left", "剩下 3 人", false},
		{"Of the one hundred\nThree people left on the island, all were rescued.", "3 people left on the island", "島上剩下 3 人", false},
		{"The rescue team reached one hundred\nThree people left on the island, and brought them home.", "3 people left on the island", "島上剩下 3 人", false},
		{"We reached one hundred\nThree people left in the queue and checked their tickets.", "3 people left in the queue", "還有 3 人排隊", false},
		{"The total reached one hundred\nThree seats left in the hall, of which twenty were accessible.", "3 seats left in the hall", "大廳剩下 3 個座位", false},
		{"There were one hundred\nThree people left in the queue.", "3 people left in the queue", "還有 3 人排隊", false},
		{"We arrived one hundred\nThree minutes later than planned.", "3 minutes later than planned", "比預定時間晚 3 分鐘", false},
		{"We arrived one hundred\nThree minutes earlier than planned.", "3 minutes earlier", "提前 3 分鐘", false},
		{"We handled case twenty — three minutes later we stopped.", "23 minutes", "等了 23 分鐘", false},
		{"We handled case twenty—three minutes later we stopped.", "3 minutes", "等了 3 分鐘", true},
		{"We handled case twenty\nthree minutes later we stopped.", "23 minutes", "等了 23 分鐘", false},
		{"We handled case twenty\nthree minutes later we stopped.", "3 minutes", "等了 3 分鐘", true},
		{"We waited twenty three minutes.", "23 minutes", "等了 23 分鐘", true},
		{"We waited 3 minutes.", "twenty three minutes", "等了 3 分鐘", false},
		{"We waited 23 minutes.", "twenty-three minutes", "等了 23 分鐘", true},
		{"We help each other.", "We help one another.", "我們互相幫忙", true},
		{"We counted twenty one books.", "1 book", "1 本書", false},
		{"We sold books.", "sold one book", "賣出一本書", false},
		{"We sold one book.", "sold 1 book", "賣出一本書", true},
		{"等了三分鐘。", "3 minutes", "等了 3 分鐘", true},
		{"We waited three minutes.", "3 seconds", "等了 3 秒", false},
		{"We sold 3 books and 4 pens.", "three books", "賣了四支筆", false},
		{"One of several teams delivered the prototype.", "1 prototype", "1 個原型", false},
	} {
		rows := repairSegments()
		rows[0]["source_text"] = tc.source
		draft := repairFields(map[string]any{
			"summary_full_original": strings.Replace(repairValidOriginal, "- Setup", tc.en, 1),
			"summary_full_zh":       strings.Replace(repairValidChinese, "- 設定", tc.zh, 1),
		})
		script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
		_, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 0)
		if (err == nil) != tc.ok {
			t.Errorf("case %v: %v", tc, err)
		}
	}
}

func TestReadingRepairOutcome(t *testing.T) {
	rows := repairSegments()
	rows[0]["source_text"] = "We sold 3 books."
	first := repairReplyOf(t, repairFields(nil))
	bad := repairReplyOf(t, repairFields(map[string]any{"summary_zh": "", "summary_full_original": ""}))
	mismatched := repairReplyOf(t, map[string]any{"summary_full_original": repairValidOriginal + " with 3 books"})
	for _, tc := range []struct {
		reply  repairReply
		reason string
	}{
		{mismatched, "六欄不完整"},
		{repairReply{body: "private"}, "補修回覆格式無效"},
		{repairReply{err: errors.New("private")}, "補修模型呼叫失敗"},
	} {
		script := &repairScript{replies: []repairReply{first, bad, tc.reply}}
		var stats ai.ReadingStats
		got, err := ai.GenerateReadingWithStats(script.complete, rows, nil, "", 1, &stats)
		if err == nil || stats.Repaired != 0 || !strings.Contains(stats.Reason, tc.reason) || strings.Contains(stats.Reason, "private") || got["summary_full_original"] != repairValidOriginal {
			t.Errorf("partial repair %v: stats %v", tc.reason, stats)
		}
	}
}

func TestReadingRetainsCompatibleFullSummary(t *testing.T) {
	rows := repairSegments()
	rows[0]["source_text"] = "We sold 3 books and 4 pens."
	for _, keepOriginal := range []bool{true, false} {
		prior := repairFields(map[string]any{"summary_full_original": repairValidOriginal + " 3 books", "summary_full_zh": repairValidChinese + " 3 本書"})
		next := repairFields(map[string]any{"summary_full_original": repairValidOriginal + " sold 4 pens", "summary_full_zh": repairValidChinese + " 賣出 4 支筆"})
		want := repairFields(prior)
		if keepOriginal {
			next["summary_full_original"] = repairValidOriginal + " sold 3 books"
			want["summary_full_original"] = next["summary_full_original"]
		} else {
			next["summary_full_zh"] = repairValidChinese + " 賣出 3 本書"
			want["summary_full_zh"] = next["summary_full_zh"]
		}
		script := &repairScript{replies: []repairReply{repairReplyOf(t, prior), repairReplyOf(t, next), {body: "{}"}}}
		got, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 1)
		if err == nil || got["summary_full_original"] != want["summary_full_original"] || got["summary_full_zh"] != want["summary_full_zh"] {
			t.Errorf("lost the compatible summary, original=%v", keepOriginal)
		}
	}
}

func TestReadingStrictHelperChecksSource(t *testing.T) {
	invalid := repairReplyOf(t, repairFields(map[string]any{"intro_original": "We sold 800 books."}))
	script := &repairScript{replies: []repairReply{invalid}}
	if got, err := ai.GenerateReadingAssets(script.complete, repairSegments(), nil); err == nil || got != nil {
		t.Fatal("a new reading with unsupported facts should fail")
	}
}

func TestReadingCountsOnlyAppliedPairRepair(t *testing.T) {
	rows := repairSegments()
	rows[0]["source_text"] = "We sold 3 books and 4 pens."
	prior := repairFields(map[string]any{"summary_full_original": repairValidOriginal + " 3 books", "summary_full_zh": repairValidChinese + " 3 本書"})
	broken := repairFields(map[string]any{"summary_full_original": "", "summary_full_zh": ""})
	repaired := map[string]any{"summary_full_original": repairValidOriginal + " sold 3 books", "summary_full_zh": repairValidChinese + " 4 支筆"}
	script := &repairScript{replies: []repairReply{repairReplyOf(t, prior), repairReplyOf(t, broken), repairReplyOf(t, repaired)}}
	var stats ai.ReadingStats
	got, err := ai.GenerateReadingWithStats(script.complete, rows, nil, "", 1, &stats)
	if err == nil || stats.Flagged != 2 || stats.Repaired != 1 || got["summary_full_original"] != repaired["summary_full_original"] || got["summary_full_zh"] != prior["summary_full_zh"] {
		t.Fatalf("unexpected partial pair repair: %v", stats)
	}
}

func TestFirstChunkFailureRecordsReason(t *testing.T) {
	rows := repairSegments()
	rows[0]["source_text"] = strings.Repeat("!", ai.TranscriptBudget+1)
	empty := repairReply{body: "{}"}
	for _, tc := range []struct {
		replies []repairReply
		reason  string
	}{
		{[]repairReply{empty, empty, empty}, "沒有可用重點"},
		{[]repairReply{{err: errors.New("private")}}, "分段模型呼叫失敗"},
	} {
		script := &repairScript{replies: tc.replies}
		var stats ai.ReadingStats
		got, err := ai.GenerateReadingWithStats(script.complete, rows, nil, "", 2, &stats)
		if err == nil || got != nil || !strings.Contains(stats.Reason, "1 段") || !strings.Contains(stats.Reason, tc.reason) || strings.Contains(stats.Reason, "private") || len(script.calls) != len(tc.replies) {
			t.Errorf("unexpected initial chunk result: %v", stats)
		}
	}
}
