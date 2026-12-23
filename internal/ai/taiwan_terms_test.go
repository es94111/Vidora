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

// Every row either stands on its own or stays silent until its evidence is
// there. Each cue is tried alone, so a cue that cannot work is found here.
func TestTaiwanTermCoverage(t *testing.T) {
	rows, err := csv.NewReader(strings.NewReader(taiwanCSV)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for i, row := range rows[1:] {
		count[row[5]]++
		if row[5] == "topic" {
			continue
		}
		line := i + 2
		want := "[" + row[0] + "] " + row[1] + " → " + row[2] + "\n"
		if row[2] == "" {
			want = "[" + row[0] + "] " + row[1] + "（保留原文拼法）\n"
		}
		alone := taiwanHints([]string{row[1]}, "")
		if row[5] == "safe" {
			if !strings.Contains(alone, want) {
				t.Errorf("line %d: %q missing in %q", line, want, alone)
			}
			continue
		}
		if alone != "" {
			t.Errorf("line %d: hint without evidence: %s", line, alone)
		}
		for _, term := range taiwanUsage.terms[termKey(row[1])] {
			if term.domain != row[0] || term.target != row[2] {
				continue
			}
			for _, cue := range term.cues {
				if got := taiwanHints([]string{row[1], cue}, ""); !strings.Contains(got, want) {
					t.Errorf("line %d: cue %q gives no hint: %q", line, cue, got)
				}
			}
		}
		for _, alias := range strings.Split(row[4], "|") {
			if alias != "" && !strings.Contains(taiwanHints([]string{alias}, ""), "（"+alias+"） → "+row[2]) {
				t.Errorf("line %d: no hint for the Chinese name %q", line, alias)
			}
		}
	}
	if count["topic"] != 11 || count["safe"] < 300 || count["domain"]+count["nearby"] < 300 {
		t.Fatalf("rows by evidence: %v", count)
	}
}

func TestTaiwanTableIsStrict(t *testing.T) {
	const topic = "網球,,,,,topic,tennis,,\n"
	for _, tc := range []struct{ row, want string }{
		{"網球,Lob,挑高球,zh-TW,,,,,", "evidence"},
		{"網球,Lob,挑高球,zh-TW,,maybe,,,", "evidence"},
		{"網球,Lob,挑高球,zh-TW,,nearby,,,", "needs cues"},
		{"網球,Lob,挑高球,zh-TW,,safe,tennis,,", "needs cues"},
		{"羽球,Lob,挑高球,zh-TW,,domain,,,", "topic row"},
		{"網球,,挑高球,zh-TW,,safe,,,", "source"},
		{"網球,Lob,,zh-TW,,safe,,,", "tgt_lng"},
		{"網球,Lob,挑高球,auto,,safe,,,", "tgt_lng"},
		{"網球,Lob,挑高球,zh-TW,,safe,,,upper", "case"},
		{"網球,Lob,挑高球,zh-TW,,nearby,volley||net,,", "list"},
		{"網球,Lob,挑高球,zh-TW,,nearby,Volley,,", "list"},
		{"網球,Lob shot,挑高球,zh-TW,,nearby,lob,,", "part of the term"},
		{"網球,Lob,挑高球,zh-TW,,nearby,打出挑高球,,", "repeats its target"},
		{"網球,Lob,挑高球,zh-TW,,safe,,volley,", "does not contain"},
		{"網球,Lob,挑高球,zh-TW,,safe,,,\n網球,Lob,吊球,zh-TW,,nearby,net,,", "line 4"},
		{"網球,Lob,挑高球,zh-TW,高球,safe,,,\n網球,Clear,長球,zh-TW,高球,safe,,,", "line 4"},
		{"網球,Lob,挑高球,zh-TW,,safe,,lob a question,\n網球,Lob a question,提問,zh-TW,,safe,,,", "line 4"},
		{"網球,Lob,挑高球", "line 3"},
	} {
		_, err := loadTaiwanUsage(taiwanColumns + "\n" + topic + tc.row + "\n")
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "line ") {
			t.Errorf("%q: %v", tc.row, err)
		}
	}
	if _, err := loadTaiwanUsage("domain,source\n"); err == nil {
		t.Error("missing columns accepted")
	}
	if _, err := loadTaiwanUsage(taiwanColumns + "\n" + topic + "網球,Lob,挑高球,zh-TW,,domain,,lob a question,\n"); err != nil {
		t.Error(err)
	}
}

// Senses that a real 52-minute talk received and the model then used.
func TestTaiwanMeasuredWrongSenses(t *testing.T) {
	for _, tc := range []struct {
		texts     []string
		nearby    string
		forbidden []string
	}{
		{[]string{"the constraints are very similar", "to the ones we had when we wrote software by hand"}, "you still run every test case", []string{"資料範圍"}},
		{[]string{"so when the genie writes the code", "which of us deserves the credit"}, "I went to university and took a course", []string{"學分"}},
		{[]string{"from my perspective, that word was hijacked"}, "the camera is on and the lens is over there", []string{"透視"}},
		{[]string{"we had an experimental discrete math class", "in high school"}, "I played in a band and loved the music", []string{"實驗音樂", "班級", "類別"}},
	} {
		got := taiwanHints(tc.texts, tc.nearby)
		for _, forbidden := range tc.forbidden {
			if strings.Contains(got, forbidden) {
				t.Errorf("%q: %s", tc.texts, got)
			}
		}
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
		{"使用数据库", "資料庫", "資料範圍"},
		{"神经网络", "神經網路", "神經網絡 →"},
		{"這個模块的变量", "變數", "程式庫"},
		// The general word for a sensor is not the part inside a camera.
		{"温度传感器", "感測器", "感光元件"},
		{"The image sensor of a mirrorless camera", "感光元件", "感測器"},
		{"The robot has a sensor on each arm", "感測器", "感光元件"},
		// The right field still brings the specialist sense.
		{"Codeforces lists the constraints below the statement", "Constraints → 資料範圍", "限制"},
		{"The seminar gives one credit; you need 120 credit hours", "Credit → 學分", "信用"},
		{"Perspective drawing starts with a vanishing point", "Perspective → 透視", "觀點"},
		{"an evening of experimental music", "Experimental music → 實驗音樂", "實驗性"},
		{"The homeroom teacher knows everyone in the class", "Class → 班級", "類別"},
		{"The class has one constructor and a subclass", "Class → 類別", "班級"},
		{"這個 class 的建構子由子類別繼承", "Class → 類別", "班級"},
		{"I was in third grade", "Grade → 年級", "成績"},
		{"The grading is simple: homework is half the grade", "Grade → 成績", "年級"},
		{"This course has a syllabus", "Course → 課程", "球場"},
		{"Set up the camera, then rotate the focus ring until the focus is right", "Focus → 對焦", "專注"},
	} {
		got := taiwanHints([]string{tc.input}, "")
		if !strings.Contains(got, tc.yes) || strings.Contains(got, tc.no) {
			t.Errorf("%q: %s", tc.input, got)
		}
	}
	for _, input := range []string{
		"MySQL JavaScripted Java_Parser CSharp reclassify iPhone",
		// One word alone does not say which sense is meant.
		"class", "CLASS", "Any questions about class? Your classmates will thank you", "grade", "query", "jury's answer",
		// Evidence for two senses is evidence for neither.
		"The class size is ten, and the subclass overrides the class",
		// Phrases that contain a term and mean something else.
		"Of course, over the course of the semester you will see",
		"The graduation requirements give credit to nobody",
		"First-class functions and a constructor",
		"The first class ticket and a subclass",
		"She is majoring in physics and wrote a major version",
		"The set of tennis balls is set up over there",
		"Without exception",
		// A cue has to be more than an ordinary word of the same spelling.
		"You should try rugby", "Try scrum with your team", "This license permits copying",
		"He sat down to settle the score", "People react to each component",
		// Product names are ordinary words in lower case.
		"an apple and the google of rust, meta and swift, not Java island",
		"iPhone users ate an apple", "Facebook is very meta", "raw data from the camera",
	} {
		if got := taiwanHints([]string{input}, ""); got != "" && !strings.Contains(got, "Google") {
			t.Errorf("%q: %s", input, got)
		}
	}
	for input, want := range map[string]string{
		"Apple sold the iPhone":           "Apple（保留原文拼法）",
		"Meta owns Facebook":              "Meta（保留原文拼法）",
		"Rust has a borrow checker":       "Rust（保留原文拼法）",
		"Shoot in RAW, not JPEG":          "RAW → 原始檔",
		"openai and OpenAI":               "OpenAI（保留原文拼法）",
		"The İstanbul office uses OpenAI": "OpenAI（保留原文拼法）",
	} {
		if got := taiwanHints([]string{input}, ""); !strings.Contains(got, want) {
			t.Errorf("%q: %s", input, got)
		}
	}
	if got := taiwanHints([]string{"JavaScript and a class, CLASS or Class with a subclass"}, "", []GlossaryTerm{{Source: "Class", Target: "自訂"}, {Source: "JavaScript", Target: "JS"}}); got != "" {
		t.Fatal(got)
	}
}

func TestTaiwanEvidenceDistance(t *testing.T) {
	filler := strings.Repeat("and then we went on to something else ", 10)
	// A cue row needs its cue within a few subtitles, before or after.
	for _, texts := range [][]string{{"the constructor runs", "for each class"}, {"for each class", "the constructor runs"}} {
		if got := taiwanHints(texts, ""); !strings.Contains(got, "類別") {
			t.Errorf("%q: %s", texts, got)
		}
	}
	if got := taiwanHints([]string{"the constructor runs", filler, "for each class"}, ""); got != "" {
		t.Error(got)
	}
	if got := taiwanHints([]string{"for each class"}, "the constructor runs "+filler); got != "" {
		t.Error(got)
	}
	// A domain row accepts the whole context that the caller passes.
	if got := taiwanHints([]string{"she saved a break point"}, "Welcome to Wimbledon "+filler); !strings.Contains(got, "破發點") {
		t.Error(got)
	}
}

// Unify sends source and draft together. A wrong draft must not look like
// evidence for the sense it got wrong.
func TestTaiwanDraftIsNoEvidence(t *testing.T) {
	if got := taiwanHints([]string{"which of us deserves the credit", "我們誰該拿到學分"}, ""); got != "" {
		t.Error(got)
	}
	if got := taiwanHints([]string{"the credit is yours", "學分是你的"}, ""); got != "" {
		t.Error(got)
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
		custom := []GlossaryTerm{{Source: "Cloud Storage", Target: "私有雲"}}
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
		if strings.Contains(p, "Class → ") {
			t.Errorf("guessed a sense of Class in pass %d", calls)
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
		translatePromptContext(nil, speechAround{before: context}, []orderedObject{item}),
		translatePromptContext(nil, speechAround{after: context}, []orderedObject{item}),
	} {
		if !strings.Contains(prompt, "Paper → 紙") || strings.Contains(prompt, "JavaScript（保留原文拼法）") {
			t.Error("use context to select meanings only")
		}
	}
}

func TestSpeechTimingFields(t *testing.T) {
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
