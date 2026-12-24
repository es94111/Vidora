package ai_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// The cue comes from a real talk: fillers and repeated words stay in the
// transcript, while a model quoting it writes the sentence cleaned up.
func quoteRows() []map[string]any {
	return []map[string]any{
		{"start_ms": 1000, "end_ms": 9000, "source_text": "So, uh, the the genie is, um, it is a tool that that you have to supervise every single day.",
			"translated_text": "所以這個精靈是一個你每天都得監督的工具。"},
		{"start_ms": 9000, "end_ms": 15000, "source_text": "You do not have to trust the first answer it gives you.",
			"translated_text": "你不必相信它給你的第一個答案。"},
		{"start_ms": 65000, "end_ms": 70000, "source_text": "We shipped 735 packages in in October and two tests failed.",
			"translated_text": "我們十月出了 735 個套件，有兩項測試失敗。"},
	}
}

func quoteSummary(quotesEN, quotesZH string) map[string]any {
	return repairFields(map[string]any{
		"summary_full_original": "## Core conclusion\nTreat it as a tool.\n\n## Chapter highlights\n- [00:00:01] Supervision\n\n" +
			"## Key quotes\n" + quotesEN + "\n\n## Action items\n- Check the answers.",
		"summary_full_zh": "## 核心結論\n把它當成工具。\n\n## 章節重點\n- [00:00:01] 監督\n\n" +
			"## 關鍵引述\n" + quotesZH + "\n\n## 行動項目\n- 檢查答案。",
	})
}

func section(t *testing.T, body, heading string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, "## "+heading+"\n")
	if !ok {
		t.Fatalf("no %q section in:\n%s", heading, body)
	}
	text, _, _ := strings.Cut(rest, "\n## ")
	return strings.TrimSpace(text)
}

func TestSummaryPrintsTheTranscriptForAQuote(t *testing.T) {
	const genie = `- [00:00:01] “the genie is, um, it is a tool that that you have to supervise every single day.”`
	const genieZH = "- [00:00:01] 「所以這個精靈是一個你每天都得監督的工具。」"
	for _, tc := range []struct{ name, en, zh, wantEN, wantZH string }{
		{"the measured case",
			`- [00:00:01] "the genie is a tool that you have to supervise every single day."`, "- [00:00:01] 「精靈是你每天都要監督的工具。」",
			genie, genieZH},
		{"an explanation after the quote",
			`- [00:00:01] "the genie is a tool that you have to supervise every single day." — It needs care.`, "- [00:00:01] 「精靈是你每天都要監督的工具。」（譯文）：需要留意。",
			genie + " — It needs care.", genieZH + "（譯文）：需要留意。"},
		{"an explanation on the next line",
			"1. \"The genie is a tool that you have to supervise every single day\" (00:01)\n   Meaning: it needs care.", "- 00:01：「精靈是你每天都要監督的工具。」\n  - 需要留意。",
			strings.TrimSuffix(genie, ".”") + "”\n  Meaning: it needs care.", genieZH + "\n  - 需要留意。"},
		{"a wrong time is replaced in both languages",
			`- [00:01:05] "the genie is a tool that you have to supervise every single day."`, "- [00:01:05] 「精靈是你每天都要監督的工具。」",
			genie, genieZH},
		{"a line without quotation marks",
			"- 00:09：You do not have to trust the first answer it gives you.", "- 00:09：你不必相信第一個答案。",
			"- [00:00:09] “You do not have to trust the first answer it gives you.”", "- [00:00:09] 「你不必相信它給你的第一個答案。」"},
		{"a reversed negation is left out",
			`- [00:00:09] "You do have to trust the first answer it gives you."`, "- [00:00:09] 「你必須相信第一個答案。」",
			repairNoQuoteEN, repairNoQuoteZH},
		{"a changed number is left out",
			`- [00:01:05] "We shipped 753 packages in October and two tests failed."`, "- [00:01:05] 「我們出了 753 個套件。」",
			repairNoQuoteEN, repairNoQuoteZH},
		{"only the quote nobody said is left out, in both languages",
			"- [00:00:09] \"This sentence was never said by anyone here.\"\n- [00:00:01] \"the genie is a tool that you have to supervise every single day.\"",
			"- [00:00:09] 「這裡沒有人說過這句話。」\n- [00:00:01] 「精靈是你每天都要監督的工具。」",
			genie, genieZH},
		{"a quote missing from the Chinese list is added",
			`- [00:00:01] "the genie is a tool that you have to supervise every single day."`, repairNoQuoteZH,
			genie, genieZH},
		{"the time on a line of its own",
			"- [00:00:01]\n  \"the genie is a tool that you have to supervise every single day.\"", "- [00:00:01]\n  「精靈是你每天都要監督的工具。」",
			genie, genieZH},
		{"another sentence for having no quote", "No direct quotes were provided.", "沒有引述。", repairNoQuoteEN, repairNoQuoteZH},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := &repairScript{replies: []repairReply{repairReplyOf(t, quoteSummary(tc.en, tc.zh))}}
			got, err := ai.GenerateReviewedAssets(script.complete, quoteRows(), nil, "", 0)
			if err != nil {
				t.Fatal(err)
			}
			if en := section(t, got["summary_full_original"], "Key quotes"); en != tc.wantEN {
				t.Errorf("original\n got %s\nwant %s", en, tc.wantEN)
			}
			if zh := section(t, got["summary_full_zh"], "關鍵引述"); zh != tc.wantZH {
				t.Errorf("Chinese\n got %s\nwant %s", zh, tc.wantZH)
			}
		})
	}
}

func TestSummaryWithoutTranslationQuotesTheOriginal(t *testing.T) {
	rows := quoteRows()
	delete(rows[1], "translated_text")
	draft := quoteSummary(`- [00:00:09] "You do not have to trust the first answer"`, "- [00:00:09] 「第一個答案不必信。」")
	script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
	got, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 0)
	if want := "- [00:00:09] “You do not have to trust the first answer”"; err != nil || section(t, got["summary_full_zh"], "關鍵引述") != want {
		t.Fatal(err, got["summary_full_zh"])
	}
}

func TestReadingRemovesMarksAroundWordsNobodySaid(t *testing.T) {
	draft := quoteSummary(repairNoQuoteEN, repairNoQuoteZH)
	draft["intro_original"] = `The "genie" is a helpful assistant and a "tool". A "supervised assistant", he argues.`
	draft["summary_original"] = "He said “nobody ever has to check the answers”, then stopped."
	draft["intro_zh"] = "講者把「精靈」稱為「受監督的助理」。"
	script := &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
	got, err := ai.GenerateReviewedAssets(script.complete, quoteRows(), nil, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"intro_original":   `The "genie" is a helpful assistant and a "tool". A supervised assistant, he argues.`,
		"summary_original": "He said nobody ever has to check the answers, then stopped.",
		"intro_zh":         "講者把「精靈」稱為受監督的助理。",
	} {
		if got[key] != want {
			t.Errorf("%s = %s, want %s", key, got[key], want)
		}
	}
}

func TestOneBrokenFieldLeavesTheOthers(t *testing.T) {
	valid := quoteSummary(repairNoQuoteEN, repairNoQuoteZH)
	invented := "這裡談到 915 個套件。"
	english := strings.Repeat("This text was not translated at all. ", 4)
	for key, value := range map[string]any{
		"intro_original": "It covers 915 packages.", "intro_zh": invented,
		"summary_original": "It covers 915 packages.", "summary_zh": english,
		"summary_full_original": strings.Replace(textOfJSON(t, valid["summary_full_original"]), "Supervision", "Supervision of 915 packages", 1),
		"summary_full_zh":       "沒有標題的內容",
	} {
		for _, rounds := range []int{0, 1} {
			draft := repairFields(valid)
			draft[key] = value
			bad := repairReplyOf(t, draft)
			script := &repairScript{replies: []repairReply{bad, bad, bad, bad, bad, bad}}
			var stats ai.ReadingStats
			got, err := ai.GenerateReadingWithStats(script.complete, quoteRows(), nil, "", rounds, &stats)
			if err == nil || len(got) != 5 || got[key] != "" {
				t.Errorf("%s, %d rounds: kept %d fields, %v", key, rounds, len(got), err)
			}
			if !strings.Contains(stats.Reason, key) || strings.Contains(stats.Reason, "915") || strings.Contains(err.Error(), "915") {
				t.Errorf("%s: reason %q, error %v", key, stats.Reason, err)
			}
		}
	}
}

func TestReviewCompletesAPartialDraft(t *testing.T) {
	valid := repairReplyOf(t, quoteSummary(repairNoQuoteEN, repairNoQuoteZH))
	draft := quoteSummary(repairNoQuoteEN, repairNoQuoteZH)
	draft["intro_zh"] = "這裡談到 915 個套件。"
	bad := repairReplyOf(t, draft)
	script := &repairScript{replies: []repairReply{bad, bad, valid}}
	got, err := ai.GenerateReviewedAssets(script.complete, quoteRows(), nil, "", 1)
	if err != nil || len(got) != 6 || len(script.calls) != 3 {
		t.Fatal(err, len(got), len(script.calls))
	}
}

func TestRepairNamesFieldStatementAndReason(t *testing.T) {
	draft := quoteSummary(repairNoQuoteEN, repairNoQuoteZH)
	draft["intro_zh"] = "先談監督。這裡談到 915 個套件。"
	draft["summary_original"] = "Fill it with 120 litres. Then wait."
	script := &repairScript{replies: []repairReply{repairReplyOf(t, draft), repairReplyOf(t, quoteSummary(repairNoQuoteEN, repairNoQuoteZH)), {err: errors.New("stop")}}}
	var stats ai.ReadingStats
	got, _ := ai.GenerateReadingWithStats(script.complete, quoteRows(), nil, "", 1, &stats)
	if len(got) != 6 || stats.Repaired != 2 {
		t.Fatal(len(got), stats)
	}
	messages := script.calls[1].messages
	repairExpectContains(t, "repair request", textOfJSON(t, messages[len(messages)-1].Content),
		"- intro_zh：重要數字或單位沒有原文依據", "這裡談到 915 個套件", "- summary_original：計量單位沒有原文依據", "Fill it with 120 litres")
	repairExpectAbsent(t, "repair request", textOfJSON(t, messages[len(messages)-1].Content), "先談監督", "Then wait")
	repairExpectContains(t, "job log", stats.Reason, "intro_zh：重要數字或單位沒有原文依據", "summary_original：計量單位沒有原文依據")
	repairExpectAbsent(t, "job log", stats.Reason, "915", "litres")
}

func TestReadingStillBlocks(t *testing.T) {
	invented := map[string]any{}
	for key, value := range quoteSummary(repairNoQuoteEN, repairNoQuoteZH) {
		invented[key] = textOfJSON(t, value) + " 915 packages"
	}
	noSubstance := repairReplyOf(t, invented)
	english := strings.Repeat("Nothing here was written in the language asked for. ", 4)
	chinese := strings.Repeat("這份內容沒有使用逐字稿的語言撰寫。", 4)
	wrongLanguage := repairReplyOf(t, map[string]any{
		"intro_original": chinese, "summary_original": chinese, "intro_zh": english, "summary_zh": english,
		"summary_full_original": "## Core conclusion\n" + chinese + "\n## Chapter highlights\n[00:00:01] 監督\n## Key quotes\n\n## Action items\n無",
		"summary_full_zh":       "## 核心結論\n" + english + "\n## 章節重點\n[00:00:01] Care\n## 關鍵引述\n\n## 行動項目\nNone",
	})
	unreadable := repairReply{body: "private reply"}
	quota := &ai.PlainError{Message: "額度不足。", Status: 429}
	good := quoteSummary(repairNoQuoteEN, repairNoQuoteZH)
	good["intro_zh"] = "這裡談到 915 個套件。"
	for name, replies := range map[string][]repairReply{
		"no substance":              {noSubstance, noSubstance},
		"wrong language":            {wrongLanguage, wrongLanguage},
		"unreadable":                {unreadable, unreadable, unreadable},
		"quota":                     {{err: quota}},
		"quota during the repair":   {repairReplyOf(t, good), {err: quota}},
		"quota during reformatting": {repairReplyOf(t, repairFields(map[string]any{"summary_full_zh": "沒有標題"})), {err: quota}},
	} {
		script := &repairScript{replies: replies}
		var stats ai.ReadingStats
		got, err := ai.GenerateReadingWithStats(script.complete, quoteRows(), nil, "", 2, &stats)
		if err == nil || got != nil || len(script.calls) != len(replies) || strings.Contains(stats.Reason, "private") {
			t.Errorf("%s: kept %v after %d calls, %v, %v", name, got, len(script.calls), err, stats)
		}
		if strings.HasPrefix(name, "quota") && !errors.Is(err, error(quota)) {
			t.Errorf("%s: lost the error type: %v", name, err)
		}
	}
}

func TestFullSummaryPairStaysConsistent(t *testing.T) {
	draft := quoteSummary(repairNoQuoteEN, repairNoQuoteZH)
	draft["summary_full_original"] = strings.Replace(textOfJSON(t, draft["summary_full_original"]), "Supervision", "735 packages", 1)
	bad := repairReplyOf(t, draft)
	script := &repairScript{replies: []repairReply{bad}}
	got, err := ai.GenerateReviewedAssets(script.complete, quoteRows(), nil, "", 0)
	if err == nil || len(got) != 5 || got["summary_full_original"] == "" {
		t.Fatalf("a pair with different figures was kept: %d fields, %v", len(got), err)
	}
	// The figures inside a verified quote belong to the transcript. They must
	// not make the two languages disagree.
	draft = quoteSummary(`- [00:01:05] "We shipped 735 packages in October and two tests failed."`, "- [00:01:05] 「十月交付許多套件。」")
	script = &repairScript{replies: []repairReply{repairReplyOf(t, draft)}}
	if got, err = ai.GenerateReviewedAssets(script.complete, quoteRows(), nil, "", 0); err != nil || len(got) != 6 {
		t.Fatal(err, len(got))
	}
}

func TestReadingPromptAsksForWhatTheCheckAccepts(t *testing.T) {
	script := &repairScript{replies: []repairReply{repairReplyOf(t, repairFields(nil))}}
	if _, err := ai.GenerateReadingAssets(script.complete, repairSegments(), nil); err != nil {
		t.Fatal(err)
	}
	prompt := repairMessage(t, script.calls[0], "user")
	repairExpectContains(t, "prompt", prompt, "- [HH:MM:SS] “逐字稿原句” — 說明", repairNoQuoteEN, repairNoQuoteZH)

	// Follow the requested form literally and check that it survives.
	line := strings.NewReplacer("HH:MM:SS", "00:00:09", "逐字稿原句", "You do not have to trust the first answer it gives you.", "說明", "Check it.").Replace("- [HH:MM:SS] “逐字稿原句” — 說明")
	script = &repairScript{replies: []repairReply{repairReplyOf(t, quoteSummary(line, "- [00:00:09] 「譯文」 — 要檢查。"))}}
	got, err := ai.GenerateReviewedAssets(script.complete, quoteRows(), nil, "", 0)
	if err != nil || section(t, got["summary_full_original"], "Key quotes") != line {
		t.Fatal(fmt.Sprint(err), got["summary_full_original"])
	}
}

func chineseRows() []map[string]any {
	return []map[string]any{
		{"start_ms": 1000, "end_ms": 9000, "source_text": "這堂課談怎麼駕馭AI，讓 agent 長時間執行任務，而且不會中途出錯。", "translated_text": "這堂課談如何駕馭 AI"},
		{"start_ms": 9000, "end_ms": 15000, "source_text": "接著介紹賽局理論，說明 Nash equilibrium 為什麼是核心。", "translated_text": "接著介紹賽局理論"},
	}
}

// Asked for an "original" of a Chinese talk full of English terms, models wrote it
// in English. The check refused that, so no new summary was ever stored.
func TestChineseTalkHasOneSummary(t *testing.T) {
	draft := map[string]any{"intro_zh": "講者說明怎麼讓 agent 長時間工作而不出錯。", "summary_zh": "重點是「駕馭AI」。", "intro_original": "An intro nobody asked for.",
		"summary_full_zh": "## 核心結論\n先學會駕馭。\n\n## 章節重點\n- [00:00:01] 駕馭\n- [00:00:09] 賽局\n\n" +
			"## 關鍵引述\n- [00:00:09] 「說明 Nash equilibrium 為什麼是核心」 — 全課的主軸\n- [00:00:01] 「沒有人說過這句話」\n\n## 行動項目\n- 講者未明示"}
	english := map[string]any{}
	for key, value := range draft {
		english[key] = value
	}
	english["intro_zh"] = strings.Repeat("This lecture explains how an agent keeps working without mistakes. ", 3)
	good := repairReplyOf(t, draft)
	script := &repairScript{replies: []repairReply{repairReplyOf(t, english), good, good}}
	var stats ai.ReadingStats
	got, err := ai.GenerateReadingWithStats(script.complete, chineseRows(), nil, "[00:00:01] 駕馭\n[00:00:09] 賽局", 1, &stats)
	if err != nil || len(got) != 3 || got["intro_zh"] != draft["intro_zh"] || got["summary_zh"] != draft["summary_zh"] || stats.Repaired != 1 || stats.Completed != 1 {
		t.Fatalf("%v, %v, %+v", got, err, stats)
	}
	if quotes := section(t, got["summary_full_zh"], "關鍵引述"); quotes != "- [00:00:09] 「說明 Nash equilibrium 為什麼是核心」 — 全課的主軸" {
		t.Errorf("quotes %q", quotes)
	}
	system, user := repairMessage(t, script.calls[0], "system"), repairMessage(t, script.calls[0], "user")
	repairExpectContains(t, "request", user, "產生以下三個欄位", "逐字稿原句", "這堂課談怎麼駕馭AI")
	repairExpectAbsent(t, "request", system+user, "_original", "原文版本使用", "雙語", "兩種語言", "譯文", "譯引", "這堂課談如何駕馭 AI")
	repair, review := script.calls[1].messages, script.calls[2].messages
	repairExpectContains(t, "repair request", textOfJSON(t, repair[len(repair)-1].Content), "- intro_zh：語言不符。問題所在：這一欄要用台灣繁體中文寫")
	repairExpectContains(t, "review request", textOfJSON(t, review[len(review)-1].Content), "只回傳修訂後的完整三欄 JSON。")
}

// chapteredTalk is a talk of so many minutes with a chapter in each, and highlights
// is a summary that covers the listed ones.
func chapteredTalk(minutes int) (rows []map[string]any, index string) {
	for i := range minutes {
		rows = append(rows, map[string]any{"start_ms": i * 60_000, "end_ms": i*60_000 + 50_000, "source_text": "And now we turn to the next topic of the talk."})
		index += fmt.Sprintf("[00:%02d:00] Topic\n", i)
	}
	return rows, index
}

func highlights(chapters ...int) map[string]any {
	en, zh := "", ""
	for _, i := range chapters {
		name := strings.Repeat("a", i%20+2) + strings.Repeat("b", i/20)
		en += fmt.Sprintf("- [00:%02d:00] Topic %s\n", i, name)
		zh += fmt.Sprintf("- [00:%02d:00] 主題 %s\n", i, name)
	}
	return repairFields(map[string]any{
		"summary_full_original": strings.Replace(repairValidOriginal, "- Setup", en, 1),
		"summary_full_zh":       strings.Replace(repairValidChinese, "- 設定", zh, 1),
	})
}

func TestRepairListsEveryChapterOfALongTalk(t *testing.T) {
	rows, index := chapteredTalk(45)
	every := []int{}
	for i := range 45 {
		every = append(every, i)
	}
	script := &repairScript{replies: []repairReply{repairReplyOf(t, highlights(0, 1)), repairReplyOf(t, highlights(every...)), {err: errors.New("stop")}}}
	var stats ai.ReadingStats
	got, _ := ai.GenerateReadingWithStats(script.complete, rows, nil, index, 1, &stats)
	messages := script.calls[1].messages
	repairExpectContains(t, "repair request", textOfJSON(t, messages[len(messages)-1].Content), "[00:00:00]、[00:01:00]", "[00:43:00]、[00:44:00]\n")
	if stats.Repaired != 2 || !strings.Contains(got["summary_full_zh"], "[00:44:00]") {
		t.Errorf("%+v, %q", stats, got["summary_full_zh"])
	}
}

// Leaving out a chapter is no false statement. The fullest version is worth more
// than none, or than one about an earlier transcript.
func TestSummaryThatLeavesOutAChapterIsKept(t *testing.T) {
	rows, index := chapteredTalk(4)
	some, fewer := repairReplyOf(t, highlights(0, 1, 3)), repairReplyOf(t, highlights(0, 3))
	for name, replies := range map[string][]repairReply{
		"the best of the first draft":  {some, some, fewer, fewer},
		"the best of the later review": {fewer, fewer, some, some},
	} {
		script := &repairScript{replies: replies}
		got, err := ai.GenerateReviewedAssets(script.complete, rows, nil, index, 1)
		if err == nil || !strings.Contains(err.Error(), "章節起點覆蓋不完整") || len(got) != 6 {
			t.Errorf("%s: %d fields, %v", name, len(got), err)
		}
		for _, key := range []string{"summary_full_original", "summary_full_zh"} {
			if !strings.Contains(got[key], "[00:01:00]") {
				t.Errorf("%s: %s = %q", name, key, got[key])
			}
		}
	}
	invented := highlights(0, 1, 3)
	invented["summary_full_zh"] = strings.Replace(textOfJSON(t, invented["summary_full_zh"]), "主題", "915 個套件", 1)
	bad := repairReplyOf(t, invented)
	script := &repairScript{replies: []repairReply{bad, bad}}
	if got, _ := ai.GenerateReviewedAssets(script.complete, rows, nil, index, 1); got["summary_full_zh"] != "" {
		t.Errorf("a false statement was kept: %q", got["summary_full_zh"])
	}
}
