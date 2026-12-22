package captions

import (
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// spoken builds one stored sentence with evenly spaced word timings and the
// translation cue that covers it exactly, as the pipeline stores them.
func spoken(id int, start, end int64, source, target string) (map[string]any, map[string]any) {
	fields := strings.Fields(source)
	words := make([]any, 0, len(fields))
	step := (end - start) / int64(len(fields))
	for i, word := range fields {
		from := start + int64(i)*step
		to := from + step
		if i == len(fields)-1 {
			to = end
		}
		words = append(words, map[string]any{"text": word, "start_ms": from, "end_ms": to})
	}
	row := map[string]any{"id": id, "start_ms": start, "end_ms": end, "source_text": source, "translated_text": target, "word_timings": words}
	cue := map[string]any{"id": id + 1000, "start_ms": start, "end_ms": end, "text": target, "source_segment_ids": []any{id}, "source_word_ranges": []any{}}
	return row, cue
}

type stored struct {
	start, end     int64
	source, target string
}

func track(lines ...stored) (rows, cues []map[string]any) {
	for i, line := range lines {
		row, cue := spoken(i+1, line.start, line.end, line.source, line.target)
		rows, cues = append(rows, row), append(cues, cue)
	}
	return rows, cues
}

func shown(rows, cues []map[string]any) []map[string]any {
	pages, _ := PlaybackTranslations(rows, cues, BudgetFromSettings(nil))
	return pages
}

// The guest player, the owner's player and every file must show the same text
// at the same time, whichever entry point prepared it.
func assertSameEverywhere(t *testing.T, rows, cues []map[string]any) {
	t.Helper()
	budget := BudgetFromSettings(nil)
	list := func(pages []map[string]any) string {
		var out strings.Builder
		for _, page := range pages {
			from, to := boundsOf(page)
			out.WriteString(FormatTimestamp(from, false) + " --> " + FormatTimestamp(to, false) + "\n" + stringOf(page["text"]) + "\n\n")
		}
		return strings.TrimSpace(out.String())
	}
	own := list(shown(rows, cues))
	splitRows, splitCues := PlaybackSplit(rows, cues, budget)
	guest, _ := PlaybackTranslations(splitRows, splitCues, budget)
	if got := list(guest); got != own {
		t.Errorf("guest player\n%s\nowner\n%s", got, own)
	}
	files := map[string]string{
		"download": ExportTrack(rows, "vtt", "translated", cues, nil),
		"bundle":   PrepareTranslatedExport(splitRows, splitCues, nil)("vtt", "translated"),
	}
	for name, file := range files {
		if got := strings.TrimSpace(strings.TrimPrefix(file, "WEBVTT\n\n")); got != own {
			t.Errorf("%s\n%s\nowner\n%s", name, got, own)
		}
	}
	times := regexp.MustCompile(`\d\d:\d\d:\d\d.\d{3} --> \S+`)
	srt := times.FindAllString(ExportTrack(rows, "srt", "bilingual", cues, nil), -1)
	if got := strings.ReplaceAll(strings.Join(srt, "\n"), ",", "."); got != strings.Join(times.FindAllString(own, -1), "\n") {
		t.Errorf("bilingual srt times\n%s\nowner\n%s", got, own)
	}
}

func TestClausesStayBesideTheirEnglish(t *testing.T) {
	rows, cues := track(stored{0, 8000,
		"Because our database grows every day, the team decided to move all the old data to the new system",
		"因為我們的資料庫每天都在成長，所以團隊決定把舊的資料全部搬到新的系統上"})
	var second int64
	for _, word := range rows[0]["word_timings"].([]any) {
		if entry := word.(map[string]any); entry["text"] == "the" {
			second = toInt(entry["start_ms"])
			break
		}
	}
	pages := shown(rows, cues)
	if len(pages) != 2 {
		t.Fatalf("pages = %+v, want one per clause", pages)
	}
	if pages[0]["text"] != "因為我們的資料庫每天都在成長" || pages[0]["source_text"] != "Because our database grows every day," ||
		pages[1]["text"] != "所以團隊決定把舊的資料全部搬到新的系統上" || !strings.HasPrefix(stringOf(pages[1]["source_text"]), "the team decided") {
		t.Errorf("clauses beside the wrong English: %+v", pages)
	}
	_, firstEnd := boundsOf(pages[0])
	from, to := boundsOf(pages[1])
	if firstEnd != second || from != second || to != 8000 {
		t.Errorf("Chinese shown until %d and from %d to %d, want no gap at %d", firstEnd, from, to, second)
	}
	assertSameEverywhere(t, rows, cues)

	// JSON downloads and imports store this cut, so it has to pair as well.
	pieces, cut := SentenceSplit(rows, cues, BudgetFromSettings(nil))
	if len(cut) != 2 || toInt(cut[1]["start_ms"]) != second || !strings.HasPrefix(cut[0]["text"].(string), "因為") {
		t.Errorf("stored cut %+v over %d pieces", cut, len(pieces))
	}
}

func TestOverlapAffectsOnlyItsOwnLines(t *testing.T) {
	lines := []stored{{0, 500, "Okay?", "好嗎？"}, {3000, 5000, "This is the second line.", "這是第二行"},
		{4999, 7000, "This is the third line.", "這是第三行"}, {9000, 9400, "Right.", "沒錯"}, {12000, 14000, "The end.", "結束"}}
	rows, cues := track(lines...)
	for name, got := range map[string][]map[string]any{"translated": shown(rows, cues), "original": func() []map[string]any {
		sources, _ := PlaybackSources(rows)
		return sources
	}()} {
		if len(got) != len(lines) {
			t.Fatalf("%s: %d lines, want %d", name, len(got), len(lines))
		}
		for index, want := range map[int]int64{0: 1200, 1: 5000, 3: 10200} {
			if _, end := boundsOf(got[index]); end != want {
				t.Errorf("%s line %d ends at %d, want %d", name, index, end, want)
			}
		}
	}
	assertSameEverywhere(t, rows, cues)
}

func TestReadingTimeCountsLatinAndDigits(t *testing.T) {
	// Three Han characters, and 24 letters, digits and points at half a cell.
	if got := readingMS("", "用 Kubernetes 部署 PostgreSQL 16.2"); got != 1667 {
		t.Errorf("reading time = %d ms, want 1667", got)
	}
	if got := readingMS("", "資料庫每天都在"); got != 778 {
		t.Errorf("Han only = %d ms, want 778", got)
	}
}

func TestNoFinalCommaOrPeriod(t *testing.T) {
	rows, cues := track(
		stored{0, 6000, "If you do not have any tests, you will not dare to change it.", "如果你完全沒有寫任何的測試，你就不會敢去修改這些程式碼。"},
		stored{8000, 10000, "Is it 3.5?", "是 3.5 嗎？"},
		stored{12000, 14000, "He gave up…", "他放棄了…"})
	pages := shown(rows, cues)
	var texts []string
	for _, page := range pages {
		texts = append(texts, stringOf(page["text"]))
	}
	if got := strings.Join(texts, "|"); got != "如果你完全沒有寫任何的測試|你就不會敢去修改這些程式碼|是 3.5 嗎？|他放棄了…" {
		t.Errorf("shown texts %s", got)
	}
	if cues[0]["text"] != "如果你完全沒有寫任何的測試，你就不會敢去修改這些程式碼。" {
		t.Error("changed the stored translation")
	}
	assertSameEverywhere(t, rows, cues)
	// A wrapped line inside one ASS event ends like a cue.
	rows, cues = track(stored{0, 1900, "First check the results, then restart the whole service.", "先檢查所有的結果，然後再重新啟動整個服務"})
	if ass := ExportTrack(rows, "ass", "translated", cues, nil); !strings.Contains(ass, `先檢查所有的結果\N然後再`) {
		t.Error(ass)
	}
}

func TestLongSentenceIsCutAtAClause(t *testing.T) {
	rows, cues := track(stored{0, 12000,
		"I recently found a book about programming and it says that you should ask the users for some examples before you start",
		"我最近找到一本談程式設計的書 書裡說你應該先向使用者要一些範例再開始動手"})
	pages := shown(rows, cues)
	if len(pages) < 2 || pages[0]["text"] != "我最近找到一本談程式設計的書" {
		t.Fatalf("pages %+v", pages)
	}
	for _, page := range pages {
		if start, end := boundsOf(page); end-start > 7000 {
			t.Errorf("shown for %d ms: %v", end-start, page["text"])
		}
	}
	// Three characters are no better than a long cue.
	rows, cues = track(stored{0, 8000, "Well, thank you all.", "謝謝大家來這裡。"})
	if pages := shown(rows, cues); len(pages) != 1 {
		t.Errorf("shredded a short answer: %+v", pages)
	}
	assertSameEverywhere(t, rows, cues)
}

func TestSentencesPairBeforeLength(t *testing.T) {
	// No word timings, and two sentences that are ten seconds long each.
	rows, cues := track(stored{0, 20000, "第一句原文在這裡。第二句原文在這裡。", "第一句翻譯在這裡。第二句翻譯在這裡。"})
	rows[0]["word_timings"] = []any{}
	pages := shown(rows, cues)
	if len(pages) != 2 || pages[0]["end_ms"] != int64(10000) || pages[1]["source_text"] != "第二句原文在這裡。" || pages[1]["text"] != "第二句翻譯在這裡" {
		t.Fatalf("pages %+v", pages)
	}
	assertSameEverywhere(t, rows, cues)
}

func TestShortOrFastCuesJoinTheirSentence(t *testing.T) {
	rows, cues := track(
		stored{0, 3000, "If you have no tests at all,", "如果你完全沒有寫測試"},
		stored{3000, 3700, "you will not dare", "你就不敢"},
		stored{3700, 5500, "to change the code.", "修改程式碼"},
		stored{5500, 8000, "That is a different problem.", "那是另一個問題"})
	pages := shown(rows, cues)
	if len(pages) != 3 || pages[1]["text"] != "你就不敢修改程式碼" || pages[1]["source_text"] != "you will not dare to change the code." || pages[2]["text"] != "那是另一個問題" {
		t.Fatalf("pages %+v", pages)
	}
	assertSameEverywhere(t, rows, cues)
	for name, change := range map[string]func(){
		"another speaker": func() { rows[2]["speaker"] = "B" },
		"a pause":         func() { rows[2]["start_ms"], cues[2]["start_ms"] = 4300, 4300 },
		"a hand-set time": func() { cues[2]["start_ms"] = 3800 },
	} {
		rows, cues = track(stored{0, 3000, "If you have no tests at all,", "如果你完全沒有寫測試"},
			stored{3000, 3700, "you will not dare", "你就不敢"}, stored{3700, 5500, "to change the code.", "修改程式碼"})
		change()
		if pages := shown(rows, cues); pages[len(pages)-1]["text"] != "修改程式碼" {
			t.Errorf("joined across %s: %+v", name, pages)
		}
	}
	// A comma the translator dropped at the end of a cue is needed inside one.
	rows, cues = track(stored{0, 700, "In fact,", "其實"}, stored{700, 3000, "we never tried.", "我們從沒試過"})
	if pages := shown(rows, cues); len(pages) != 1 || pages[0]["text"] != "其實，我們從沒試過" {
		t.Errorf("pages %+v", pages)
	}
}

func TestTinyGapsClose(t *testing.T) {
	rows, cues := track(stored{0, 2000, "This is the first line.", "這是第一行"},
		stored{2300, 4000, "This is the second line.", "這是第二行"}, stored{6000, 8000, "This is the last line.", "這是最後一行"})
	pages := shown(rows, cues)
	for index, want := range []int64{2300, 4500, 8000} {
		if _, end := boundsOf(pages[index]); end != want {
			t.Errorf("line %d ends at %d, want %d", index, end, want)
		}
	}
	assertSameEverywhere(t, rows, cues)
}

func TestHandDividedCuesStay(t *testing.T) {
	rows, _ := track(stored{0, 9000, "We looked at every single option, and then we decided to start again from the very beginning", ""})
	rows[0]["translated_text"] = "我們看過每個選項，然後決定從頭來過"
	cues := []map[string]any{
		{"id": 5, "start_ms": 0, "end_ms": 700, "text": "我們", "source_segment_ids": []any{1}},
		{"id": 6, "start_ms": 701, "end_ms": 6000, "text": "看過每個選項", "source_segment_ids": []any{1}},
		{"id": 7, "start_ms": 6001, "end_ms": 9000, "text": "然後決定從頭來過，", "source_segment_ids": []any{1}},
	}
	pages := shown(rows, cues)
	if len(pages) != 3 || pages[2]["text"] != "然後決定從頭來過" {
		t.Fatalf("pages %+v", pages)
	}
	for index, page := range pages {
		from, to := boundsOf(page)
		if start, end := boundsOf(cues[index]); from != start || to != end || page["id"] != cues[index]["id"] {
			t.Errorf("moved a hand-made boundary: %+v", page)
		}
	}
}

func TestHandSetTimesStay(t *testing.T) {
	rows, cues := track(stored{0, 700, "We tried", "我們試過"}, stored{700, 1400, "every single", "每一個"}, stored{1400, 3000, "option.", "選項"},
		stored{3300, 3900, "Right.", "沒錯"}, stored{6000, 8000, "The end.", "結束"})
	// UpdateSegment stores new times on the row and its cue and drops the words.
	for _, i := range []int{1, 3} {
		rows[i]["word_timings"] = []any{}
	}
	pages := shown(rows, cues)
	if len(pages) != len(cues) {
		t.Fatalf("pages %+v", pages)
	}
	for _, i := range []int{1, 3} {
		from, to := boundsOf(pages[i])
		if start, end := boundsOf(cues[i]); from != start || to != end {
			t.Errorf("line %d moved to %d-%d", i, from, to)
		}
	}
	assertSameEverywhere(t, rows, cues)
}

// Any track keeps its words, its onsets and its stored rows.
func TestDisplayTimelineProperties(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	english := strings.Fields("we the system, because users 12 GB moved data. to Kubernetes quickly and never tests, but um Gene Kim always writes code? so that it works")
	chinese := []string{"我們", "系統", "因為", "使用者", "12 GB", "搬移資料", "，", "到 Kubernetes", "很快", "而且", "從來", "沒有測試", "。", "但是", "他", "總是", "寫程式碼", "？", "、", " ", "所以", "可以", "運作"}
	for round := 0; round < 300; round++ {
		var lines []stored
		at := int64(random.Intn(2000))
		for i := 0; i < 1+random.Intn(8); i++ {
			var source, target strings.Builder
			for j := 0; j < 1+random.Intn(25); j++ {
				source.WriteString(english[random.Intn(len(english))] + " ")
			}
			target.WriteString("好")
			for j := 0; j < random.Intn(16); j++ {
				target.WriteString(chinese[random.Intn(len(chinese))])
			}
			end := at + 200 + int64(random.Intn(11000))
			lines = append(lines, stored{at, end, strings.TrimSpace(source.String()), strings.TrimSpace(target.String())})
			at = end + []int64{0, 0, 0, 120, 700, 2500, -1}[random.Intn(7)]
		}
		rows, cues := track(lines...)
		// An edited row has no word times.
		for _, row := range rows {
			if random.Intn(5) == 0 {
				delete(row, "word_timings")
			}
		}
		keptRows, keptCues := make([]map[string]any, len(rows)), make([]map[string]any, len(cues))
		var want strings.Builder
		for i := range rows {
			keptRows[i], keptCues[i] = cloneMap(rows[i]), cloneMap(cues[i])
			want.WriteString(withoutMarks(stringOf(cues[i]["text"])))
		}
		pages := shown(rows, cues)
		if got := spokenText(pages); got != want.String() {
			t.Fatalf("round %d text\n%s\nwant\n%s", round, got, want.String())
		}
		if !reflect.DeepEqual(rows, keptRows) || !reflect.DeepEqual(cues, keptCues) {
			t.Fatalf("round %d changed the stored track", round)
		}
		ids := map[string]bool{}
		for i, page := range pages {
			start, end := boundsOf(page)
			if end <= start || ids[stringOf(page["id"])] {
				t.Fatalf("round %d page %+v", round, page)
			}
			ids[stringOf(page["id"])] = true
			if i > 0 {
				_, before := boundsOf(pages[i-1])
				if start < before-1 {
					t.Fatalf("round %d page %d starts at %d before %d", round, i, start, before)
				}
			}
		}
		assertNoFlash(t, rows, pages)
		assertSameEverywhere(t, rows, cues)
		if t.Failed() {
			t.Fatalf("round %d", round)
		}
	}
}

// sentence is one translation unit over several rows.
func sentence(first int, target string, lines ...stored) (rows, cues []map[string]any) {
	ids := []any{}
	for i, line := range lines {
		row, _ := spoken(first+i, line.start, line.end, line.source, "")
		rows, ids = append(rows, row), append(ids, first+i)
	}
	rows[0]["translated_text"] = target
	return rows, []map[string]any{{"id": first + 1000, "start_ms": lines[0].start, "end_ms": lines[len(lines)-1].end,
		"text": target, "source_segment_ids": ids, "source_word_ranges": []any{}}}
}

// assertNoFlash checks that no source line outlasts its translation. The player
// shows it until its extended end, and without a translated page beside it, it
// would announce a missing translation.
func assertNoFlash(t *testing.T, rows, pages []map[string]any) {
	t.Helper()
	sources, _ := PlaybackSources(rows, pages...)
	for _, row := range sources {
		from, to := boundsOf(row)
		for _, page := range pages {
			if start, end := boundsOf(page); start <= from && end > from {
				from = end
			}
		}
		if from < to {
			t.Errorf("no Chinese from %d to %d", from, to)
		}
	}
}

// A row without word times holds the whole sentence to its stored times.
func TestCorrectedSentenceEndsWithItsTranslation(t *testing.T) {
	rows, cues := sentence(1, "我們發現根本沒有人看過這張圖", stored{0, 3000, "So what we found out was", ""}, stored{3000, 6000, "that nobody had read the map.", ""})
	delete(rows[0], "word_timings")
	next, cue := spoken(3, 7200, 9000, "And that was new.", "這倒是新鮮事")
	rows, cues = append(rows, next), append(cues, cue)
	assertNoFlash(t, rows, shown(rows, cues))
}

func assertShort(t *testing.T, pages []map[string]any) {
	t.Helper()
	for _, page := range pages {
		if from, to := boundsOf(page); to-from > maxCueMS {
			t.Errorf("%d ms for %q", to-from, page["text"])
		}
	}
}

// A mark that no line may be cut behind must not keep the whole sentence whole.
func TestLongSentenceWithAMarkThatHoldsTogether(t *testing.T) {
	for _, mark := range []string{"？", "？——", "……，", "！，"} {
		rows, cues := sentence(1, "那這對每天在這裡工作的人來說到底意味著什麼"+mark+"這表示我們全都得從頭來過，而老實說，在場沒有人想再做一次",
			stored{0, 5000, "So what does that really mean for the people who work here every single day,", ""},
			stored{5000, 10000, "well, it means that we all have to start over from the very beginning", ""},
			stored{10000, 15000, "and honestly nobody in this room wants to do that again.", ""})
		if pages := shown(rows, cues); len(pages) < 3 {
			t.Errorf("%s: %d pages", mark, len(pages))
		} else {
			assertShort(t, pages)
		}
	}
}

// Some recognisers write no marks at all. A long run of such sentences still has
// to be cut.
func TestLongRunWithoutMarksIsCut(t *testing.T) {
	var rows, cues []map[string]any
	at := int64(0)
	for i := range 24 {
		source := "and then we went on to look at the next part of the whole system that nobody had really understood before that day in march"
		row, cue := sentence(3*i+1, "然後 我們 繼續 看 整個 系統 的 下一個 部分 在 三月 那天 之前 從來 沒有 人 真正 理解 過 它 是 怎麼 運作 的",
			stored{at, at + 5000, source[:42], ""}, stored{at + 5000, at + 10000, source[43:80], ""}, stored{at + 10000, at + 14500, source[81:], ""})
		rows, cues = append(rows, row...), append(cues, cue...)
		at += 14500
	}
	assertShort(t, shown(rows, cues))
}

// Every player shows one cue at a time, so two people who talk at once share it.
func TestTwoSpeakersShareTheScreen(t *testing.T) {
	rows, cues := track(
		stored{0, 6000, "I think the new release was a success for the whole team.", "我覺得這次的新版本很成功"},
		stored{2500, 4300, "No, it was not.", "不，並沒有"},
		stored{6200, 9000, "Then tell me what went wrong.", "那你告訴我哪裡出了問題"},
		stored{8600, 11000, "Nobody had tested it.", "沒有人測試過"})
	rows[1]["speaker"], rows[3]["speaker"] = "B", "B"
	rows[0]["speaker"], rows[2]["speaker"] = "A", "A"
	pages := shown(rows, cues)
	if len(pages) != 3 || pages[0]["text"] != "我覺得這次的新版本很成功\n不，並沒有" || !strings.Contains(stringOf(pages[0]["source_text"]), "\nNo, it was not.") {
		t.Fatalf("pages %+v", pages)
	}
	for i := 1; i < len(pages); i++ {
		_, before := boundsOf(pages[i-1])
		if from, _ := boundsOf(pages[i]); from < before {
			t.Errorf("page %d starts at %d while the one before lasts until %d", i, from, before)
		}
	}
	assertSameEverywhere(t, rows, cues)
}

func TestKnownWordsAreNotCut(t *testing.T) {
	text := "我們寫的程式跑得很快"
	inside := strings.Index(text, "式")
	for _, at := range textBreaks(text) {
		if at.offset == inside {
			t.Error("程式 was cut")
		}
	}
}

// withoutMarks and spokenText compare texts apart from the marks a cue drops
// at its end and the space or comma a joint may need.
func withoutMarks(text string) string {
	return strings.NewReplacer("，", "", "。", "", "、", "", "；", "", " ", "").Replace(text)
}

func spokenText(pages []map[string]any) string {
	var out strings.Builder
	for _, page := range pages {
		out.WriteString(stringOf(page["text"]))
	}
	return withoutMarks(out.String())
}
