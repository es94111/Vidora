package captions

import (
	"fmt"
	"testing"
)

func talk(lines ...string) []map[string]any {
	rows := []map[string]any{}
	for i, line := range lines {
		rows = append(rows, map[string]any{"id": int64(i + 1), "start_ms": int64(i) * 2000, "end_ms": int64(i)*2000 + 1900, "source_text": line, "translated_text": ""})
	}
	return rows
}

func TestChineseTalkIsItsOwnTrack(t *testing.T) {
	rows := talk("這堂課談賽局理論。", "用 AI 来做分析。", "Nash equilibrium.", "就是均衡。", "下課。", "")
	segments, cues := OwnWords(rows, nil)
	got := []string{}
	for _, segment := range segments {
		got = append(got, segment["translated_text"].(string))
	}
	if want := "[這堂課談賽局理論。 用 AI 來做分析。 Nash equilibrium. 就是均衡。 下課。 ]"; fmt.Sprint(got) != want || len(cues) != 0 {
		t.Errorf("subtitles %q, cues %v", got, cues)
	}
	if rows[0]["translated_text"] != "" {
		t.Error("the stored rows were changed")
	}
	if missing := Untranslated(segments, cues); len(missing) != 0 {
		t.Errorf("missing: %v", missing)
	}

	// An earlier release had the talk translated into the same language. What was
	// written then stays, and a line that lost it speaks for itself.
	rows[0]["translated_text"] = "這堂課介紹賽局理論"
	stored := []map[string]any{{"id": int64(40), "ordinal": 0, "start_ms": int64(0), "end_ms": int64(1900), "text": "這堂課介紹賽局理論", "source_segment_ids": []any{"1"}}}
	segments, cues = OwnWords(rows, stored)
	if len(cues) != 5 || cues[0]["text"] != "這堂課介紹賽局理論" || cues[1]["text"] != "用 AI 來做分析。" || cues[4]["ordinal"] != 4 ||
		segments[0]["translated_text"] != "這堂課介紹賽局理論" || segments[4]["translated_text"] != "下課。" {
		t.Errorf("segments %v\ncues %v", segments, cues)
	}
}

func TestOtherLanguagesAreStillTranslated(t *testing.T) {
	for _, rows := range [][]map[string]any{
		talk("This is a lecture.", "Thank you."),
		talk("今日は天気がいいです", "東京大学"),
		talk("請先自我介紹。", "I work at a small company.", "你們做什麼？", "We build tools for doctors."),
	} {
		if segments, cues := OwnWords(rows, nil); segments[0]["translated_text"] != "" || len(cues) != 0 || len(Untranslated(segments, cues)) != len(rows) {
			t.Errorf("%v", segments)
		}
	}
}
