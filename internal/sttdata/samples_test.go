package sttdata

import "testing"

func TestLongSentencesRespectSpeakerPausesAndSource(t *testing.T) {
	row := func(start, end int, speaker, text string) map[string]any {
		return map[string]any{"start_ms": start, "end_ms": end, "speaker": speaker, "source_text": text, "translated_text": "這是一句不可以當作訓練標記的翻譯文字。"}
	}
	rows := []map[string]any{
		row(0, 2600, "A", "嗯，我我想再說一次，"),
		row(2800, 6300, "A", "這裡要保留說話時的重複和停頓。"),
		row(6600, 9000, "A", "我還沒有說完，"),
		row(9100, 12600, "B", "下一位說話的內容不能連在一起。"),
		row(13000, 15000, "A", "前一句很短，"),
		row(16700, 19300, "A", "隔了很久才說下一句。"),
		row(20000, 26000, "A", ""),
		row(27000, 33500, "C", "A measurement that has to be made twice."),
	}
	samples := Candidates("one", 1, rows, 34000)
	if len(samples) != 2 || samples[0].Start != 0 || samples[0].End != 6300 || samples[0].Hint != "嗯，我我想再說一次，這裡要保留說話時的重複和停頓。" || samples[1].Speaker != "C" {
		t.Fatalf("samples %#v", samples)
	}
	if Candidates("one", 2, rows, 34000)[0].ID == samples[0].ID {
		t.Fatal("source change reused a sample")
	}
}
