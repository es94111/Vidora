package ai

import (
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaiwanTermCoverage(t *testing.T) {
	rows, err := csv.NewReader(strings.NewReader(taiwanCSV)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	domains := map[string]bool{}
	keep := 0
	for _, row := range rows[1:] {
		for _, d := range strings.Split(row[0], "、") {
			domains[d] = true
		}
		want := row[1] + " → " + row[2]
		if row[3] == "auto" {
			want = row[1] + "（保留原文拼法）"
			keep++
		}
		if got := taiwanHints([]string{row[1], row[0], "文具"}, ""); !strings.Contains(got, want) {
			t.Errorf("%s missing %q", got, want)
		}
	}
	if len(rows)-1 != 677 || keep != 36 || len(domains) != 11 {
		t.Fatalf("rows=%d keeps=%d domains=%d", len(rows)-1, keep, len(domains))
	}
}

func TestTaiwanHintSelection(t *testing.T) {
	for _, tc := range []struct{ input, yes, no string }{
		{"software verification", "Verification → 驗證", "查證"},
		{"journalist verification", "Verification → 查證", "驗證"},
		{"review verification artifacts", "Verification Artifacts → 驗證結果", "查證"},
		{"runtime verification", "Runtime Verification → 執行階段驗證", "查證"},
		{"用machine   learning訓練", "Machine Learning → 機器學習", "[教育] Learning"},
		{"Supreme Court", "Supreme Court → 最高法院", "[網球] Court"},
		{"JavaScript", "JavaScript（保留原文拼法）", "Java（"},
		{"jury’s answer", "jury's answer → 標準答案", "[法律] Jury"},
		{"使用数据库", "資料庫", "資料範圍"},
		{"神经网络", "神經網路", "神經網絡 →"},
		{"class", "班級", "法典"}, {"CLASS", "類別", "法典"},
		{"grade", "年級", "法典"}, {"Grade", "成績", "法典"},
	} {
		got := taiwanHints([]string{tc.input}, "")
		if !strings.Contains(got, tc.yes) || strings.Contains(got, tc.no) {
			t.Errorf("%q: %s", tc.input, got)
		}
	}
	if got := taiwanHints([]string{"MySQL JavaScripted Java_Parser CSharp reclassify iPhone"}, "", nil); got != "" {
		t.Fatal(got)
	}
	if got := taiwanHints([]string{"class CLASS Class"}, "", []GlossaryTerm{{"Class", "自訂"}}); got != "" {
		t.Fatal(got)
	}
}

func TestTaiwanCorrectionAndReview(t *testing.T) {
	for _, review := range []bool{false, true} {
		req := CorrectionRequest{Language: "未指定，依逐字稿實際語言校正", Terms: []GlossaryTerm{{"Cache", "自訂快取"}}}
		if review {
			req.Originals = map[int]string{1: "软件"}
		}
		got := correctionPrompt(req, []orderedObject{translationItem(1, "这个软件用 Python 和 Cache 处理数据库")})
		for _, want := range []string{"若逐字稿語言為中文", "軟體", "資料庫", "Python（保留原文拼法）", "不要翻譯", "自訂快取", "跨段"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %s, review=%v", want, review)
			}
		}
		if strings.Contains(got, "Cache → 快取") {
			t.Error("built-in overrode user term")
		}
	}
}

func TestTaiwanTranslationRequests(t *testing.T) {
	for _, mode := range []cueRequestMode{strictCues, backgroundCues, compactCues} {
		calls := 0
		complete := func(messages []Message, _ bool) (string, error) {
			calls++
			p := messages[1].Content.(string)
			for _, want := range []string{"OpenAI（保留原文拼法）", "演算法", "Machine Learning → 機器學習", "Cloud Storage → 私有雲", "全形逗號", "勿提前翻譯下一段"} {
				if !strings.Contains(p, want) {
					t.Errorf("mode %d missing %s", mode, want)
				}
			}
			if strings.Contains(p, "Cloud Storage → 雲端儲存") {
				t.Error("custom term ignored")
			}
			return `{"translations":[{"id":12,"text":"測試用譯文"}]}`, nil
		}
		rows := []map[string]any{{"id": 12, "source_text": "OpenAI Machine Learning 算法 Cloud Storage", "start_ms": 0, "end_ms": 3000, TranslationContextKey: map[string]string{}}}
		custom := []GlossaryTerm{{"Cloud Storage", "私有雲"}}
		var err error
		if mode == strictCues {
			_, err = TranslateCueBatch(complete, rows, custom, "")
		} else {
			_, err = TranslateCueBatchOnce(complete, rows, custom, "", mode == compactCues)
		}
		if err != nil || calls != 1 {
			t.Fatalf("mode %d: %v (%d calls)", mode, err, calls)
		}
	}
}

type captureSTT func(*http.Request) (*http.Response, error)

func (f captureSTT) Do(r *http.Request) (*http.Response, error) { return f(r) }
func TestTaiwanSpeechPrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"zh", "en", ""} {
		do := captureSTT(func(r *http.Request) (*http.Response, error) {
			if err := r.ParseMultipartForm(1024); err != nil {
				t.Fatal(err)
			}
			if got := r.FormValue("prompt"); strings.Contains(got, "繁體中文") != (lang == "zh") ||
				strings.Contains(got, "acronyms") != (lang == "en") || (lang == "" && got != "") {
				t.Errorf("unexpected hint %q for %q", got, lang)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"text":"ok"}`)), Header: http.Header{}}, nil
		})
		if _, err := openAITranscribe(context.Background(), do, Provider{Model: "whisper-1"}, "https://example.invalid", path, lang); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTaiwanVocabularyUsesContext(t *testing.T) {
	for _, tc := range []struct{ input, forbidden string }{
		{"I will use code generation on the raw data", "法典"},
		{"我給你的 raw data", "原始檔"},
		{"發表一篇 paper", "Paper → 紙"},
		{"請執行這個 task", "Task → 題目"},
		{"拿到零分", "Love"},
		{"sample on the microscope", "範例"},
		{"Let us set a goal and try this", "盤"},
	} {
		if got := taiwanHints([]string{tc.input}, ""); strings.Contains(got, tc.forbidden) {
			t.Errorf("%s: %s", tc.input, got)
		}
	}
	if got := taiwanHints([]string{"tennis set and match"}, ""); !strings.Contains(got, "Set → 盤") {
		t.Fatal(got)
	}
}

func TestTaiwanUnifyDifferentSenses(t *testing.T) {
	calls := 0
	complete := func(messages []Message, _ bool) (string, error) {
		calls++
		p := messages[1].Content.(string)
		if !strings.Contains(p, "班級") || !strings.Contains(p, "類別") {
			t.Errorf("missing Class senses in pass %d", calls)
		}
		switch calls {
		case 1:
			return `{"renderings":[{"source":"class","rendering":"班級"},{"source":"class","rendering":"類別"}]}`, nil
		case 2:
			return `{"terms":[{"source":"Class","unified":"類別"}]}`, nil
		default:
			if strings.Contains(p, "統一譯法表：\n- Class") {
				t.Error("forced global replacement")
			}
			return `{"fixes":[]}`, nil
		}
	}
	_, err := UnifyCueTexts(complete, []UnifyItem{{ID: 1, Source: "class", Text: "班級"}, {ID: 2, Source: "class", Text: "類別"}}, nil, nil)
	if err != nil || calls != 3 {
		t.Fatalf("%v %d", err, calls)
	}
}

func TestTaiwanCompactHintsAndCustomRule(t *testing.T) {
	rows, _ := csv.NewReader(strings.NewReader(taiwanCSV)).ReadAll()
	var terms []string
	for _, r := range rows[1:] {
		terms = append(terms, r[1])
	}
	if got := strings.Count(taiwanHints(terms, ""), "\n["); got != maxTaiwanHints {
		t.Fatalf("unexpected prompt size %d", got)
	}
	got := correctionPrompt(CorrectionRequest{Dictionary: []GlossaryTerm{{"软件", "特定名稱"}}}, []orderedObject{translationItem(1, "我的软件")})
	if strings.Contains(got, "軟體") || !strings.Contains(got, "软件 → 特定名稱") {
		t.Fatal("user correction must win")
	}
	if got := taiwanHints([]string{"請保留競爭對象", "The server will return the set"}, ""); strings.Contains(got, "物件") || strings.Contains(got, "接發球") || strings.Contains(got, "遺囑") {
		t.Fatal(got)
	}
}

func TestTaiwanOriginalLanguageGuard(t *testing.T) {
	for _, input := range []string{"授業を始めます", "공부 漢字", "Hello world"} {
		if autoChinese("", []string{input}) {
			t.Fatalf("%q detected as Chinese", input)
		}
	}
	if !autoChinese("auto", []string{"使用 GPT 整理檔案"}) {
		t.Fatal("Chinese automatic detection missed")
	}
}

func TestTaiwanBatchContext(t *testing.T) {
	item := translationItem(1, "Please fold the paper.")
	context := "This is a stationery exercise with JavaScript."
	for _, prompt := range []string{
		translatePromptContext(nil, context, []orderedObject{item}),
		translatePromptContext(nil, "", []orderedObject{append(item, orderedField{"before", context})}),
		correctionPrompt(CorrectionRequest{PrecedingContext: context}, []orderedObject{item}),
	} {
		if !strings.Contains(prompt, "Paper → 紙") || strings.Contains(prompt, "JavaScript（保留原文拼法）") {
			t.Error("use context to select meanings only")
		}
	}
}

func TestSpeechTimingAndEnglishReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.wav")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	for base, want := range map[string]string{DefaultBaseURL: "segment,word", "https://example.invalid": "segment"} {
		mock := captureSTT(func(r *http.Request) (*http.Response, error) {
			if err := r.ParseMultipartForm(1024); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(r.MultipartForm.Value["timestamp_granularities[]"], ","); got != want {
				t.Fatalf("timings %q, want %q", got, want)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"text":"ok"}`)), Header: http.Header{}}, nil
		})
		if _, err := openAITranscribe(context.Background(), mock, Provider{Model: DefaultTranscriptionModel}, base, path, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, originals := range []map[int]string{nil, {1: "not five"}} {
		got := correctionPrompt(CorrectionRequest{Language: "en", Originals: originals}, []orderedObject{translationItem(1, "not five")})
		for _, want := range []string{"時間切點不代表句尾", "保留否定詞", "不把相鄰 id 的內容搬過來"} {
			if !strings.Contains(got, want) {
				t.Error(want)
			}
		}
	}
}

func TestNeighborTermsDoNotAdvance(t *testing.T) {
	row := map[string]any{"source_text": "We finished testing the package.", TranslationContextKey: map[string]string{"after": "Next up is formal verification."}}
	if got := TranslationCueIssue(row, "", "接下來進行形式化驗證", nil); got != "借用鄰句術語" {
		t.Fatal(got)
	}
	row["source_text"] = "Formal verification is still running."
	if got := TranslationCueIssue(row, "", "形式化驗證仍在進行中", nil); got != "" {
		t.Fatal(got)
	}
}
