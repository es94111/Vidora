package proofread

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// answered carries out a decision and returns the transcript as it then reads.
func answered(t *testing.T, report *Report, id string, d Decision, texts map[int64]string) map[int64]string {
	t.Helper()
	changed, _, err := report.Rewrite(*report.Find(id), d, texts)
	if err != nil {
		t.Fatal(err)
	}
	next := maps.Clone(texts)
	maps.Copy(next, changed)
	report.Record(id, d)
	return next
}

var english = Options{Rounds: 7, Language: "en"}

func TestEverySpellingIsOfferedAndReplaced(t *testing.T) {
	lines := []string{"The REM model reads.", "Then REM answers.", "Realm takes a passage.", "So RE-M wins.", "A pre-REM system has Realm's reader.",
		"It opens a new realm of search.", "Thank you."}
	for label, reads := range map[string]func(int, string, string) string{
		"towards Realm": replaces("REM", "Realm", "RE-M", "Realm"),
		"towards REM":   replaces("Realm", "REM"),
	} {
		cues, m := cuesOf(lines...), &model{t: t, reads: reads}
		result := mustRun(t, cues, english, m.tools())
		texts := textsOf(cues, result.Texts)
		saved, err := json.Marshal(NewReport(cues, english, false, nil, result))
		if err != nil {
			t.Fatal(err)
		}
		for _, answer := range []string{"REM", "Realm", "RE-M", "REALM"} {
			report := &Report{}
			if err := json.Unmarshal(saved, report); err != nil {
				t.Fatal(err)
			}
			if len(report.Items) != 1 {
				t.Fatalf("%s: questions %+v", label, report.Items)
			}
			item := report.Items[0]
			offered := append([]string{item.Quote}, item.Rivals(texts)...)
			slices.Sort(offered)
			if places := item.Places(texts); !reflect.DeepEqual(offered, []string{"RE-M", "REM", "Realm"}) || !reflect.DeepEqual(places, []int64{1, 2, 3, 4, 5}) {
				t.Fatalf("%s: offered %q in %v", label, offered, places)
			}
			d := Decision{Action: ActionEdit, Text: answer}
			if answer == item.Quote {
				d = Decision{Action: ActionKeep}
			}
			want := textsOf(cuesOf("The "+answer+" model reads.", "Then "+answer+" answers.", answer+" takes a passage.", "So "+answer+" wins.",
				"A pre-"+answer+" system has "+answer+"'s reader.", lines[5], lines[6]), nil)
			if after := answered(t, report, item.ID, d, texts); !reflect.DeepEqual(after, want) || report.Open(after) != 0 {
				t.Errorf("%s, answer %s: %v", label, answer, after)
			}
		}
	}
}

func TestNameIsAskedAboutHoweverItStands(t *testing.T) {
	// With 's it is the same name, and one question is enough.
	m := &model{t: t, reads: replaces("Realm", "REM"), picks: prefers("REM")}
	result := mustRun(t, cuesOf("REM answers first.", "Then we stop.", "Realm's writer starts.", "Realm again."), english, m.tools())
	if want := []Name{{Text: "Realm", Spellings: []string{"REM"}, Cues: []int64{1, 3, 4}}}; len(result.Texts) != 0 || len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, want) {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
	// It does not change unnoticed with the word beside it.
	talk := slices.Clone(modelTalk)
	talk[2] = "The MTDN modal is trained first."
	m = &model{t: t, reads: replaces("MTDN modal", "MTDNN model"), picks: prefers("MTDNN", "model")}
	result = mustRun(t, cuesOf(talk...), english, m.tools())
	if result.Texts[3] != "The MTDN model is trained first." || len(result.Names) != 1 {
		t.Errorf("texts %v, names %+v", result.Texts, result.Names)
	}
	talk = slices.Clone(genies)
	talk[4] = "The genie dose what you say."
	m = &model{t: t, reads: replaces("genie dose", "GenAI does"), picks: prefers("GenAI does", "does")}
	result = mustRun(t, cuesOf(talk...), english, m.tools())
	if result.Texts[5] != "The genie does what you say." || len(result.Doubts) != 1 || !result.Doubts[0].Apart {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	// A spelling nobody wrote is not silently turned down.
	m = &model{t: t, reads: replaces("PostGress", "PostgreSQL", "PosGres", "PostgreSQL"), picks: prefers("PostgreSQL")}
	result = mustRun(t, cuesOf("We use PostGress here.", "It keeps rows.", "Then PosGres writes them.", "And PostGress wins."), english, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 2 || result.Doubts[0].Suggestion != "We use PostgreSQL here." {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestWordOnlyTheTitleHasMustBeHeard(t *testing.T) {
	for _, c := range [][4]string{
		{"Training Transformers", "We use performers in this talk.", "performers", "transformers"},
		{"Retrieval-guided Counterfactual Generation for QA", "This is retrieval augmented generation.", "retrieval augmented", "retrieval-guided"},
	} {
		repaired := strings.Replace(c[1], c[2], c[3], 1)
		run := func(tools func(m *model) Tools, more ...string) *Result {
			m := &model{t: t, reads: replaces(c[2], c[3]), picks: prefers(c[3])}
			return mustRun(t, cuesOf(append([]string{c[1], "Thank you."}, more...)...), Options{Rounds: 7, Language: "en", Theme: c[0]}, tools(m))
		}
		if result := run((*model).tools); len(result.Texts) != 0 || len(result.Doubts) != 1 {
			t.Errorf("%s: texts %v, doubts %+v", c[3], result.Texts, result.Doubts)
		}
		// The recording has it here, or the recogniser wrote it elsewhere.
		if result := run(func(m *model) Tools { return m.listening(repaired + " Thank you.") }); result.Texts[1] != repaired {
			t.Errorf("%s was heard: texts %v, doubts %+v", c[3], result.Texts, result.Doubts)
		}
		if result := run((*model).tools, "I like "+c[3]+" too."); result.Texts[1] != repaired {
			t.Errorf("%s stands elsewhere: texts %v, doubts %+v", c[3], result.Texts, result.Doubts)
		}
	}
}

func TestOneNumberDoesNotBecomeAnotherUnheard(t *testing.T) {
	for _, c := range [][3]string{
		{"She came in 17th place.", "17th", "16th"}, {"It is 10x faster now.", "10x", "100x"}, {"About five percent failed.", "five", "nine"},
		{"In the 1990s it began.", "1990s", "1980s"}, {"It has 5G of memory.", "5G", "9G"}, {"That is one third of it.", "third", "fourth"},
	} {
		m := &model{t: t, reads: replaces(c[1], c[2]), picks: prefers(" " + c[2] + " ")}
		if result := mustRun(t, cuesOf(c[0], "Thank you."), english, m.tools()); len(result.Texts) != 0 || len(result.Doubts) != 1 {
			t.Errorf("%s: texts %v, doubts %+v", c[1], result.Texts, result.Doubts)
		}
	}
	// A word may still have been misheard for a number.
	m := &model{t: t, reads: replaces(" for ", " four "), picks: prefers("four")}
	if result := mustRun(t, cuesOf("We have for ideas left.", "Thank you."), english, m.tools()); result.Texts[1] != "We have four ideas left." {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// The same correction is asked about once, but only where one answer covers both.
func TestPlaceTheAnswerDoesNotReachIsAskedAbout(t *testing.T) {
	m := &model{t: t, reads: replaces("paper", "article", "Paper", "Article"), picks: prefers("article", "Article")}
	cues := cuesOf("Read the paper first.", "Then we stop.", "Paper is where it starts.", "Thank you.")
	result := mustRun(t, cues, english, m.tools())
	report := NewReport(cues, english, false, nil, result)
	texts := textsOf(cues, result.Texts)
	for len(report.Items) > 0 && report.Open(texts) > 0 {
		open := report.Items[slices.IndexFunc(report.Items, func(item Item) bool { return report.Status(item, texts) == StatusOpen })]
		texts = answered(t, report, open.ID, Decision{Action: ActionAccept, Everywhere: true}, texts)
	}
	if texts[1] != "Read the article first." || texts[3] != "Article is where it starts." {
		t.Errorf("after every answer: %v", texts)
	}
}

func TestCueLongerThanAClipDoesNotKeepTheRunGoing(t *testing.T) {
	for _, seconds := range []int64{20, 27, 40} {
		m, cues, sent := &model{t: t}, cuesOf(lecture...), map[Clip]int{}
		cues[3].StartMS, cues[3].EndMS = 60000, 60000+seconds*1000
		tools := m.tools()
		tools.Independent, tools.ListenMS = true, 1800000
		tools.Listen = func(clip Clip) (string, error) {
			if sent[clip]++; clip.EndMS-clip.StartMS > clipMaxMS {
				t.Errorf("a clip of %d ms", clip.EndMS-clip.StartMS)
			}
			said := ""
			for _, cue := range cues {
				if cue.StartMS < clip.EndMS && cue.EndMS > clip.StartMS {
					said += cue.Text
				}
			}
			return said, nil
		}
		result := mustRun(t, cues, Options{Rounds: 7}, tools)
		if len(result.Rounds) > 3 || slices.Max(slices.Collect(maps.Values(sent))) > 1 {
			t.Errorf("a cue of %d s: %d rounds, clips %v", seconds, len(result.Rounds), sent)
		}
	}
}

func TestDecisionBeforeARetryIsKept(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡", "過度"), picks: prefers("過度")}
	cues, tools, stop := cuesOf(lecture...), m.tools(), errors.New("stop")
	var saved *State
	tools.Save = func(state *State) error {
		if state.Round == 2 {
			saved = state
			return stop
		}
		return nil
	}
	if _, err := Run(cues, Options{Rounds: 7}, tools, nil); !errors.Is(err, stop) || len(saved.Texts) != 1 {
		t.Fatalf("err %v, saved %+v", err, saved)
	}
	tools.Save = nil
	result, err := Run(cues, Options{Rounds: 7, Decided: map[int64]bool{2: true}}, tools, saved)
	if err != nil || len(result.Texts) != 0 {
		t.Errorf("the line a person confirmed meanwhile: %v (%v)", result.Texts, err)
	}
}
