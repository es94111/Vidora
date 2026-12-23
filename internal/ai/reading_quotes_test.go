package ai

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func spokenRows(lines ...string) *spokenText {
	var rows []spokenRow
	for i, line := range lines {
		rows = append(rows, spokenRow{text: line, sec: i * 10})
	}
	return newSpokenText(rows)
}

func TestFindQuote(t *testing.T) {
	spoken := spokenRows(
		"So, uh, the the genie is, um, it is a tool that that you have to supervise every single day.",
		"I rest between the no.",
		"You do not have to trust the first answer it gives you.",
		"We shipped 735 packages in in October and 12,345 tests ran at 99.5%.",
		"You can only merge it after two people have read the change.",
		"I don't think this works very well today.",
		"嗯，我們 我們今天不會討論資料庫的效能問題。",
		"這個這個系統，呃，每天處理三百萬筆交易。",
		"我我覺得只有管理員可以刪除這份文件。",
		"Read the manual twice.", "Then we stopped.", "Read the manual twice!",
	)
	for _, tc := range []struct {
		name, quote string
		near        int
		want        string // empty when nobody said it
	}{
		{"word for word", "the the genie is, um, it is a tool", -1, "the genie is, um, it is a tool"},
		{"fillers and repeats removed", "it is a tool that you have to supervise every single day", -1, "it is a tool that that you have to supervise every single day"},
		{"false start removed", "The genie is a tool that you have to supervise every single day.", -1, "the genie is, um, it is a tool that that you have to supervise every single day"},
		{"case, punctuation and width", "ＹＯＵ do not, have to TRUST the first answer", -1, "You do not have to trust the first answer"},
		{"apostrophes", "I don’t think this works", -1, "I don't think this works"},
		{"number formats", "12345 tests ran at 99.5 percent", -1, "12,345 tests ran at 99.5%"},
		{"short and exact", "between the no", -1, "between the no"},
		{"short and changed", "I rest between the notes.", -1, ""},
		{"negation lost", "You do have to trust the first answer it gives you", -1, ""},
		{"negation lost with the first words", "have to trust the first answer it gives you", -1, ""},
		{"negation lost with the last words", "You do", -1, ""},
		{"negation lost in a contraction", "I think this works very well today", -1, ""},
		{"negation added", "It is not a tool that you have to supervise every single day", -1, ""},
		{"number changed", "We shipped 753 packages in October and 12,345 tests ran", -1, ""},
		{"decimal changed", "We shipped 735 packages in October and 12,345 tests ran at 9.95%", -1, ""},
		{"number word changed", "You can only merge it after three people have read the change", -1, ""},
		{"limit lost", "You can merge it after two people have read the change", -1, ""},
		{"limit reversed", "You can only merge it before two people have read the change", -1, ""},
		{"nobody said it", "a completely invented sentence that nobody ever said", -1, ""},
		{"stitched from two places", "the genie is a tool two people have read the change", -1, ""},
		{"only a filler", "um", -1, ""},
		{"Chinese filler and repeat", "我們今天不會討論資料庫的效能問題", -1, "我們今天不會討論資料庫的效能問題"},
		{"Chinese repeat inside a row", "這個系統每天處理三百萬筆交易", -1, "這個系統，呃，每天處理三百萬筆交易"},
		{"Chinese single repeat", "我覺得只有管理員可以刪除", -1, "我覺得只有管理員可以刪除"},
		{"Chinese negation lost", "我們今天會討論資料庫的效能問題", -1, ""},
		{"Chinese negation lost with the first words", "會討論資料庫的效能問題", -1, ""},
		{"Chinese number changed", "這個系統每天處理五百萬筆交易", -1, ""},
		{"Chinese limit lost", "我覺得有管理員可以刪除這份文件", -1, ""},
		{"repeats inside stay as they were said", "We shipped 735 packages in October", -1, "We shipped 735 packages in in October"},
		{"nearest of two", "read the manual twice", 105, "Read the manual twice!"},
	} {
		span, ok := spoken.find(tc.quote, tc.near)
		got := spoken.text[span.from:span.to]
		if ok != (tc.want != "") || !strings.HasPrefix(tc.want, got) || len(tc.want)-len(got) > 1 {
			t.Errorf("%s: %v %q, want %q", tc.name, ok, got, tc.want)
		}
		if tc.name == "nearest of two" && spoken.rows[spoken.row(span.from)].sec != 110 {
			t.Error("picked the distant occurrence")
		}
	}
}

// Every quotation that is printed has to be in the transcript, whatever the
// model wrote, and both languages have to show the same passages.
func TestEveryPrintedQuoteIsInTheTranscript(t *testing.T) {
	random := rand.New(rand.NewPCG(13, 13))
	pick := func(words []string) string { return words[random.IntN(len(words))] }
	english := strings.Fields(`the a tool genie answer check never not only 735 12,345 7% two uh um you you're trust “first” "day" 5" can (maybe) run. it, is stop! “open`)
	chinese := strings.Fields("我們 我們 今天 不 會 討論 「效能」 三百萬 只 系統， 系統 嗯 啊 工具。 100% 「未完 GenAI")
	phrase := func(words []string, separator string, n int) string {
		var out []string
		for range n {
			out = append(out, pick(words))
		}
		return strings.Join(out, separator)
	}
	kept := 0
	for range 1500 {
		var rows []map[string]any
		for i := range 2 + random.IntN(6) {
			row := map[string]any{"start_ms": i * 7000, "end_ms": i*7000 + 6000, "source_text": phrase(english, " ", 4+random.IntN(12))}
			if random.IntN(6) == 0 {
				row["source_text"] = phrase(chinese, "", 4+random.IntN(12))
			}
			if random.IntN(5) > 0 {
				row["translated_text"] = phrase(chinese, "", 4+random.IntN(8))
			}
			rows = append(rows, row)
		}
		proof := indexReadingProof(rows, "")
		quote := func(side string) string {
			words := strings.Fields(textOf(rows[random.IntN(len(rows))][side]))
			if len(words) == 0 || random.IntN(5) == 0 {
				words = strings.Fields(phrase(english, " ", 6))
			}
			from := random.IntN(len(words))
			words = slices.Clone(words[from : from+1+random.IntN(len(words)-from)])
			if random.IntN(3) == 0 {
				words[random.IntN(len(words))] = pick(english)
			}
			words = slices.DeleteFunc(words, func(word string) bool { return word == "uh" || word == "um" })
			marks := [][2]string{{`"`, `"`}, {"“", "”"}, {"「", "」"}, {"", ""}}[random.IntN(4)]
			return marks[0] + strings.Join(words, " ") + marks[1]
		}
		list := func(side string) string {
			var lines []string
			for range random.IntN(5) {
				line := []string{"- ", "1. ", "> ", ""}[random.IntN(4)]
				line += []string{"[00:00:07] ", "**[00:14]** ", "00:21：", "[00:00:07 - 00:00:14] ", ""}[random.IntN(5)]
				lines = append(lines, line+quote(side)+[]string{"", " — why " + quote(side), " (00:00:07)", "\n  - why"}[random.IntN(4)])
			}
			return strings.Join(lines, "\n")
		}
		full := func(headings [4]string, side string) string {
			return fmt.Sprintf("## %s\nA %s b.\n\n## %s\n- [00:00:00] %s\n\n## %s\n%s\n\n## %s\n- C", headings[0], quote(side), headings[1], quote(side), headings[2], list(side), headings[3])
		}
		assets := map[string]string{
			"intro_original": "It says " + quote("source_text") + " and " + quote("source_text"), "intro_zh": "他說" + quote("translated_text") + "。",
			"summary_original": quote("source_text"), "summary_zh": quote("translated_text"),
			"summary_full_original": full([4]string{"Core conclusion", "Chapter highlights", "Key quotes", "Action items"}, "source_text"),
			"summary_full_zh":       full([4]string{"核心結論", "章節重點", "關鍵引述", "行動項目"}, "translated_text"),
		}
		settled, _ := proof.settleQuotes(assets)
		stamps := map[string][]string{}
		for key, body := range settled {
			for _, line := range strings.Split(body, "\n") {
				for _, phrase := range markedPhrases(line) {
					said := line[phrase.from:phrase.to]
					if strings.Contains(proof.spoken.text, said) || strings.HasSuffix(key, "_zh") && strings.Contains(proof.translated.text, said) {
						kept++
						continue
					}
					t.Fatalf("%s prints %q, which nobody said\n%s\nfrom\n%s", key, said, proof.spoken.text, assets[key])
				}
			}
			for _, heading := range scanSummaryHeadings(body) {
				for _, line := range strings.Split(body[heading.start:heading.end], "\n") {
					if heading.section == "quotes" && strings.HasPrefix(line, "- ") {
						stamps[key] = append(stamps[key], assetTime.FindString(line))
					}
				}
			}
		}
		if !slices.Equal(stamps["summary_full_original"], stamps["summary_full_zh"]) {
			t.Fatalf("the languages list different quotes: %v\n%s\n%s", stamps, settled["summary_full_original"], settled["summary_full_zh"])
		}
		if again, _ := proof.settleQuotes(settled); !maps.Equal(again, settled) {
			t.Fatalf("a second pass changed the text\n%v\n%v", settled, again)
		}
	}
	if kept < 1000 {
		t.Fatalf("only %d quotations were printed", kept)
	}
}

// A quote that begins behind a negation is printed with it. Taken out of its
// clause it would say the reverse.
func TestQuoteKeepsTheNegationBeforeIt(t *testing.T) {
	spoken := spokenRows("I don't think this is ready for production.", "Nobody here believes that the genie writes safe code.", "Well, it works.", "我不認為這個版本可以上線。", "沒有人相信 AI 寫的程式是安全的。",
		"然後我們就把整個資料庫搬過去，然後就沒有人發現。")
	for quote, want := range map[string]string{
		"this is ready for production": "I don't think this is ready for production",
		"the genie writes safe code":   "Nobody here believes that the genie writes safe code",
		"it works":                     "it works",
		"這個版本可以上線":                     "我不認為這個版本可以上線",
		"AI 寫的程式是安全的":                  "沒有人相信 AI 寫的程式是安全的",
		"我們就把整個資料庫搬過去，就沒有人發現": "我們就把整個資料庫搬過去，然後就沒有人發現",
	} {
		span, ok := spoken.find(quote, -1)
		if got := strings.TrimRight(spoken.text[span.from:span.to], "。."); !ok || got != want {
			t.Errorf("%q is printed as %q", quote, got)
		}
	}
}

func TestQuoteHasOneSpeaker(t *testing.T) {
	spoken := newSpokenText([]spokenRow{
		{text: "Do you trust the code it writes?", speaker: "A"}, {text: "No, I never do.", speaker: "B"}, {text: "Then tell me what you read", speaker: "B"}, {text: "before you merge anything.", speaker: "B"},
	})
	if span, ok := spoken.find("Do you trust the code it writes? No, I never do.", -1); ok {
		t.Errorf("two people became one: %q", spoken.text[span.from:span.to])
	}
	if _, ok := spoken.find("Then tell me what you read before you merge anything", -1); !ok {
		t.Error("a sentence over two rows of one speaker was refused")
	}
}

// Nobody speaks LaTeX: the -1 of an inverse matrix is not a figure to look up.
func TestFormulasAreNoFigures(t *testing.T) {
	proof := indexReadingProof([]map[string]any{
		{"start_ms": 0, "end_ms": 4000, "source_text": "The first Lambda is 3, and we want the exponential of A t."},
		{"start_ms": 4000, "end_ms": 8000, "source_text": "So we multiply S by it and by S inverse."},
	}, "")
	for text, wrong := range map[string]bool{
		`Use $e^{At} = S e^{\Lambda t} S^{-1}$ to find it.`: false,
		`將矩陣 $S$ 乘以 $e^{\Lambda t}$ 和逆矩陣 $S^{-1}$。`:         false,
		`The answer is \(S e^{\Lambda t} S^{-1}\).`:         false,
		`Multiply S by the exponential of Lambda and S^-1.`: false,
		`用 Lambda 的指數乘上 S⁻¹。`:                               false,
		`The first Lambda is 5.`:                            true,
		`The first $\lambda$ is 3, and Lambda is 5.`:        true,
		`The course costs $45 to $60.`:                      true,
		`The course costs $45-$60.`:                         true,
	} {
		if faults := proof.fieldFaults("summary_original", text); (len(faults) > 0) != wrong {
			t.Errorf("%s: %+v", text, faults)
		}
	}
}
