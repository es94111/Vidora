package subtitles

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
)

// ẞ (U+1E9E) 的小寫 ß 比原字元少一個 byte；Ⱥ (U+023A) 的小寫 ⱥ 多一個 byte。
// 大小寫不敏感的取代過去以小寫副本的 byte 位移切割原文，前者會切碎多位元組
// 字元（無效 UTF-8），後者會直接 panic。此測試守住修復後的 rune 對齊行為。
func TestReplaceCaseInsensitiveKeepsMultibyteCharactersIntact(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "ẞa", "start_ms": 0, "end_ms": 1000},
		{"id": 2, "source_text": "Ⱥx", "start_ms": 0, "end_ms": 1000},
	}
	updated, changes, err := ApplyOperations(cues, []any{
		map[string]any{"type": "replace", "find": "a", "replace": "B", "field": "source_text"},
		map[string]any{"type": "replace", "find": "x", "replace": "Y", "field": "source_text"},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("預期兩個操作都有變更，收到 %d 筆", len(changes))
	}
	for _, cue := range updated {
		text := cue["source_text"].(string)
		if !utf8.ValidString(text) {
			t.Fatalf("取代後產生無效 UTF-8：%q（bytes %v）", text, []byte(text))
		}
	}
	if got := updated[0]["source_text"]; got != "ẞB" {
		t.Errorf("cue 1 = %q，預期 %q", got, "ẞB")
	}
	if got := updated[1]["source_text"]; got != "ȺY" {
		t.Errorf("cue 2 = %q，預期 %q", got, "ȺY")
	}
}

func TestReplaceCaseInsensitiveMatchesUnicodeCase(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "İstanbul", "start_ms": 0, "end_ms": 1000},
	}
	updated, changes, err := ApplyOperations(cues, []any{
		map[string]any{"type": "replace", "find": "İSTANBUL", "replace": "OK", "field": "source_text"},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("預期 1 筆變更，收到 %d 筆", len(changes))
	}
	if got := updated[0]["source_text"]; got != "OK" {
		t.Errorf("source_text = %q，預期 %q", got, "OK")
	}
}

func TestReplaceCaseInsensitiveHonoursMatchBudget(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "aa AA aa", "start_ms": 0, "end_ms": 1000},
	}
	updated, changes, err := ApplyOperations(cues, []any{
		map[string]any{"type": "replace", "find": "aa", "replace": "X", "field": "source_text", "limit": 2},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if got := updated[0]["source_text"]; got != "X X aa" {
		t.Errorf("source_text = %q，預期 %q", got, "X X aa")
	}
	replacements := changes[0]["replacements"]
	if got := replacements.(int); got != 2 {
		t.Errorf("replacements = %d，預期 2", got)
	}
}

// 時間欄位給了但與原值相同時沒有任何變更，不得產生修訂紀錄（與 replace 的
// 「空編輯不產生修訂」規則一致）。
func TestSetTextWithUnchangedValuesRecordsNoChange(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "hello", "translated_text": "你好", "start_ms": 0, "end_ms": 1000},
	}
	updated, changes, err := ApplyOperations(cues, []any{
		map[string]any{"type": "set_text", "id": 1, "start_ms": 0, "end_ms": 1000},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if len(changes) != 0 {
		t.Fatalf("無變更的操作不得記錄變更，收到 %d 筆：%v", len(changes), changes)
	}
	if got := updated[0]["source_text"]; got != "hello" {
		t.Errorf("source_text = %q，預期 %q", got, "hello")
	}
}

// 改了原文而沒有給新翻譯時，舊翻譯必須清空（它描述的是修改前的原文）。
func TestSetTextClearsStaleTranslation(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "hello", "translated_text": "你好", "start_ms": 0, "end_ms": 1000},
	}
	updated, changes, err := ApplyOperations(cues, []any{
		map[string]any{"type": "set_text", "id": 1, "source_text": "bye"},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if got := updated[0]["translated_text"]; got != "" {
		t.Errorf("translated_text = %q，預期被清空", got)
	}
	if len(changes) != 1 {
		t.Fatalf("預期 1 筆變更，收到 %d 筆", len(changes))
	}
	if !contains(changes[0]["fields"].([]string), "translated_text") {
		t.Errorf("變更欄位應包含 translated_text：%v", changes[0]["fields"])
	}
}

func TestReplaceRegexCapsMatches(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "a1 b2 c3", "start_ms": 0, "end_ms": 1000},
	}
	updated, _, err := ApplyOperations(cues, []any{
		map[string]any{"type": "replace", "regex": true, "find": `\d`, "replace": "#", "field": "source_text", "limit": 2},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if got := updated[0]["source_text"]; got != "a# b# c3" {
		t.Errorf("source_text = %q，預期 %q", got, "a# b# c3")
	}
}

func TestMergeRequiresAdjacentCues(t *testing.T) {
	cues := []map[string]any{
		{"id": 1, "source_text": "one", "start_ms": 0, "end_ms": 1000},
		{"id": 2, "source_text": "two", "start_ms": 1000, "end_ms": 2000},
		{"id": 3, "source_text": "three", "start_ms": 2000, "end_ms": 3000},
	}
	_, _, err := ApplyOperations(cues, []any{
		map[string]any{"type": "merge", "ids": []any{1, 3}},
	})
	if err == nil {
		t.Fatal("合併不相鄰的片段應被拒絕")
	}
	if !strings.Contains(err.Error(), "相鄰") {
		t.Errorf("錯誤訊息應說明需要相鄰，收到 %q", err.Error())
	}
}

// translation_width 讓 split_long 依譯文寬度收窄原文切點，使跟著原文切段
// 的譯文也落在自己的寬度內。
func TestSplitLongPairsTranslationWidth(t *testing.T) {
	translated := strings.Repeat("字", 40)
	cue := func() map[string]any {
		return map[string]any{
			"id": 1, "start_ms": 0, "end_ms": 9000, "translated_text": translated,
			"source_text": "Back up the original file and then restart the application now",
		}
	}
	plain, _, err := ApplyOperations([]map[string]any{cue()}, []any{
		map[string]any{"type": "split_long", "max_width": 35},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	paired, changes, err := ApplyOperations([]map[string]any{cue()}, []any{
		map[string]any{"type": "split_long", "max_width": 35, "translation_width": 32},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if len(paired) <= len(plain) || len(changes) != 1 {
		t.Fatalf("配對切段 %d 段（%d 筆變更），預期多於未配對的 %d 段", len(paired), len(changes), len(plain))
	}
	joined := ""
	for _, piece := range paired {
		text := piece["translated_text"].(string)
		joined += text
		if width := segmentation.DisplayWidth(text); float64(width) > 32*1.35 {
			t.Errorf("譯文片段 %q 寬 %d，超出譯文寬度", text, width)
		}
	}
	if joined != translated {
		t.Errorf("譯文拼回 %q，預期 %q", joined, translated)
	}
}

func TestSplitLongRejectsTranslationWidthOutOfRange(t *testing.T) {
	_, _, err := ApplyOperations([]map[string]any{
		{"id": 1, "source_text": "one", "start_ms": 0, "end_ms": 1000},
	}, []any{map[string]any{"type": "split_long", "translation_width": 10}})
	if err == nil || !strings.Contains(err.Error(), "譯文寬度") {
		t.Fatalf("超出範圍的譯文寬度應被拒絕，收到 %v", err)
	}
}
