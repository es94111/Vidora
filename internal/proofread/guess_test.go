package proofread

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// A speaker who calls AI a genie, although the word never fits the topic.
var wishes = []string{"You ask the genie for a program.", "It took us a week to get started.", "The genie does what you say.", "Genie's answers look right at first.",
	"Then you read them twice.", "I tell the genie to write a test.", "That part is still hard.", "My genie wants to delete them.", "Thank you very much."}

var wishful = []int64{1, 3, 4, 6, 8}

func hearing(m *model, lines []string, independent bool, as ...string) Tools {
	tools := m.listening("")
	tools.Independent = independent
	tools.Listen = func(clip Clip) (string, error) {
		said := []string{}
		for _, cue := range cuesOf(lines...) {
			if cue.StartMS < clip.EndMS && cue.EndMS > clip.StartMS {
				said = append(said, strings.NewReplacer(as...).Replace(cue.Text))
			}
		}
		return strings.Join(said, " "), nil
	}
	return tools
}

func TestAWordTheSpeakerRepeatsIsOneQuestion(t *testing.T) {
	question := []Name{{Text: "genie", Spellings: []string{"GenAI"}, Cues: wishful, Guess: true}}
	for name, c := range map[string]struct {
		tools func(m *model) Tools
		asked []Name
		fixed bool
	}{
		"nobody listens":                    {(*model).tools, question, false},
		"another recogniser hears the same": {func(m *model) Tools { return hearing(m, wishes, true) }, question, false},
		"the same recogniser, again":        {func(m *model) Tools { return hearing(m, wishes, false) }, question, false},
		"another recogniser hears the term": {func(m *model) Tools { return hearing(m, wishes, true, "genie", "GenAI", "Genie", "GenAI") }, []Name{}, true},
	} {
		// The reader finds it everywhere, or only the overview does.
		for label, m := range map[string]*model{
			"reader":   {t: t, reads: replaces("genie", "GenAI", "Genie", "GenAI"), picks: prefers("GenAI")},
			"overview": {t: t, misheard: map[string][]string{"GenAI": {"genie"}}, picks: prefers("GenAI")},
		} {
			result := mustRun(t, cuesOf(wishes...), english, c.tools(m))
			if len(result.Doubts) != 0 || len(result.Minor) != 0 || !reflect.DeepEqual(result.Names, c.asked) {
				t.Errorf("%s, %s: doubts %+v, minor %+v, names %+v", name, label, result.Doubts, result.Minor, result.Names)
			}
			for _, id := range wishful {
				if text := result.Texts[id]; c.fixed != (text != "") || c.fixed && !spells("GenAI", text) {
					t.Errorf("%s, %s: line %d reads %q", name, label, id, text)
				}
			}
			for _, prompt := range m.prompts {
				if !c.fixed && strings.Contains(prompt, "曾聽成「genie」") {
					t.Fatalf("%s, %s: the reader was told what to find", name, label)
				}
			}
		}
	}
	// The overview alone is no reason to ask when the word fits where it stands.
	m := &model{t: t, misheard: map[string][]string{"GenAI": {"genie"}}, picks: prefers("genie", "Genie")}
	if result := mustRun(t, cuesOf(wishes...), english, m.tools()); len(result.Names)+len(result.Doubts)+len(result.Texts) != 0 {
		t.Errorf("the word fits: %+v", result)
	}
}

// A judge that takes now one word and now the other cannot tell them apart, so the
// question is about the whole recording. One that is sure asks about its places.
func TestAWaveringJudgeAsksAboutEveryPlace(t *testing.T) {
	for name, c := range map[string]struct {
		pick  func(a, b string) string // for two of the five places
		asked []Name
	}{
		"wavers":  {func(a, _ string) string { return a }, []Name{{Text: "genie", Spellings: []string{"GenAI"}, Cues: wishful, Guess: true}}},
		"is sure": {func(a, b string) string { return prefers("genie", "Genie")(a, b, "") }, []Name{{Text: "genie", Spellings: []string{"GenAI"}, Cues: []int64{1, 6, 8}, Guess: true, Only: true}}},
	} {
		m := &model{t: t, misheard: map[string][]string{"GenAI": {"genie"}}, picks: func(a, b, _ string) string {
			if strings.Contains(a, "does") || strings.Contains(a, "answers") {
				return c.pick(a, b)
			}
			return prefers("GenAI")(a, b, "")
		}}
		if result := mustRun(t, cuesOf(wishes...), english, m.tools()); len(result.Texts)+len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, c.asked) {
			t.Errorf("%s: texts %v, names %+v, doubts %+v", name, result.Texts, result.Names, result.Doubts)
		}
	}
}

// One odd place says nothing about the others.
func TestAGuessAboutOnePlaceIsAskedAboutThere(t *testing.T) {
	lines := []string{"It is about time.", "We talked about it.", "This is about done now.", "Think about that.", "What about you?"}
	m := &model{t: t, reads: replaces("about done", "almost done"), picks: prefers("almost")}
	result := mustRun(t, cuesOf(lines...), english, m.tools())
	want := []Name{{Text: "about", Spellings: []string{"almost"}, Cues: []int64{3}, Guess: true, Only: true}}
	if len(result.Texts)+len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, want) {
		t.Fatalf("texts %v, names %+v, doubts %+v", result.Texts, result.Names, result.Doubts)
	}
	report, texts := NewReport(cuesOf(lines...), english, false, nil, result), textsOf(cuesOf(lines...), nil)
	if item := report.Items[0]; !reflect.DeepEqual(item.Places(texts), []int64{3}) || !strings.Contains(item.Reason, "這一處") {
		t.Errorf("the question %+v is about %v", item, item.Places(texts))
	}
	after := answered(t, report, report.Items[0].ID, Decision{Action: ActionEdit, Text: "almost"}, texts)
	if want := textsOf(cuesOf(lines[0], lines[1], "This is almost done now.", lines[3], lines[4]), nil); !reflect.DeepEqual(after, want) || report.Open(after) != 0 {
		t.Errorf("answered: %v, %d open", after, report.Open(after))
	}
}

// What two words share, an 's, does not make them sound alike.
func TestAPossessiveSoundsLikeNothing(t *testing.T) {
	m := &model{t: t, reads: replaces("Genie's", "AI's"), picks: prefers("AI's")}
	if result := mustRun(t, cuesOf(wishes...), english, m.tools()); len(result.Texts) != 0 || len(result.Doubts) != 1 {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// A doubt about two undecided words is part of their question, or listed by itself when
// nobody has put the two to the judge.
func TestADoubtIsNeverLost(t *testing.T) {
	r := &run{options: english, at: map[int64]int{}, cues: cuesOf(wishes...)}
	for i, cue := range r.cues {
		r.at[cue.ID] = i
	}
	r.index()
	doubt := Doubt{Cue: 1, Quote: "genie", Before: wishes[0], Suggestion: "You ask the GenAI for a program.", Minor: true, Apart: true}
	for name, voted := range map[string]map[string]votes{"voted on": {pairKey("genie", "GenAI"): {1: pickNew}}, "not voted on": {}} {
		r.state = &State{Doubts: []Doubt{doubt}, Votes: voted}
		if len(voted) > 0 {
			r.state.Guesses = []Pair{{"genie", "GenAI"}}
		}
		r.prepare()
		if listed, asked := slices.Concat(r.open(), r.minor()), r.names(); len(listed)+len(asked) != 1 || len(asked) != len(voted) {
			t.Errorf("%s: listed %+v, asked %+v", name, listed, asked)
		}
	}
}

func TestTwoGuessesAboutOneWord(t *testing.T) {
	cues := cuesOf(wishes...)
	report := NewReport(cues, english, false, nil, &Result{Names: []Name{
		{Text: "genie", Spellings: []string{"GenAI"}, Cues: wishful, Guess: true}, {Text: "genie", Spellings: []string{"Gemini"}, Cues: wishful, Guess: true}}})
	if report.Items[0].ID == report.Items[1].ID {
		t.Error("two questions cannot be told apart")
	}
}

// Once is not enough to show that the recogniser can write the other word.
func TestAWordWrittenOnceIsStillAGuess(t *testing.T) {
	lines := append(slices.Clone(wishes), "Some people call it GenAI.")
	m := &model{t: t, reads: replaces("genie", "GenAI", "Genie", "GenAI"), picks: prefers("GenAI")}
	result := mustRun(t, cuesOf(lines...), english, m.tools())
	if want := []Name{{Text: "genie", Spellings: []string{"GenAI"}, Cues: wishful, Guess: true}}; len(result.Texts)+len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, want) {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
}

// A recogniser that writes both words in one line tells them apart, whatever the model
// makes of them.
func TestWordsWrittenSideBySideAreTwo(t *testing.T) {
	lines := []string{"You pay for features and futures.", "The futures are what it can still become.", "Features are what it does today.", "I trade futures for features.", "My futures got smaller.", "Thank you very much."}
	apart := []string{"You pay for features.", "The futures are what it can still become.", "Features are what it does today.", "I trade futures.", "My futures got smaller.", "Thank you very much."}
	one := func(_, _ string) string { return pickOne }
	for name, c := range map[string]struct {
		lines []string
		want  map[int64]string
	}{
		"side by side": {lines, map[int64]string{}},
		"never":        {apart, map[int64]string{2: "The features are what it can still become.", 4: "I trade features.", 5: "My features got smaller."}},
	} {
		m := &model{t: t, reads: replaces("futures", "features"), picks: prefers("features and features", "features"), sorts: one}
		if result := mustRun(t, cuesOf(c.lines...), english, m.tools()); !reflect.DeepEqual(result.Texts, c.want) || len(result.Doubts)+len(result.Names) != 0 {
			t.Errorf("%s: texts %v, doubts %+v, names %+v", name, result.Texts, result.Doubts, result.Names)
		}
	}
}

func TestAnswerAboutARepeatedWord(t *testing.T) {
	m := &model{t: t, reads: replaces("genie", "GenAI", "Genie", "GenAI"), picks: prefers("GenAI")}
	cues := cuesOf(wishes...)
	result := mustRun(t, cues, english, m.tools())
	saved, err := json.Marshal(NewReport(cues, english, false, nil, result))
	if err != nil {
		t.Fatal(err)
	}
	texts := textsOf(cues, result.Texts)
	swapped := func(to string) []string {
		lines := slices.Clone(wishes)
		for i := range lines {
			lines[i] = strings.NewReplacer("genie", to, "Genie", to).Replace(lines[i])
		}
		return lines
	}
	for answer, want := range map[string][]string{"": wishes, "genie": wishes, "GenAI": swapped("GenAI"), "Gemini": swapped("Gemini")} {
		report := &Report{}
		if err := json.Unmarshal(saved, report); err != nil {
			t.Fatal(err)
		}
		item := report.Items[0]
		if len(report.Items) != 1 || item.Quote != "genie" || !reflect.DeepEqual(item.Rivals(texts), []string{"GenAI"}) || !reflect.DeepEqual(item.Places(texts), wishful) ||
			!strings.Contains(item.Reason, "5 處") {
			t.Fatalf("question %+v, offered %q in %v", report.Items, item.Rivals(texts), item.Places(texts))
		}
		d := Decision{Action: ActionEdit, Text: answer}
		if answer == "" {
			d = Decision{Action: ActionKeep}
		}
		after := answered(t, report, item.ID, d, texts)
		if !reflect.DeepEqual(after, textsOf(cuesOf(want...), nil)) || report.Open(after) != 0 {
			t.Errorf("answer %q: %v", answer, after)
		}
		// Taken back, the question returns with the same choice.
		report.Record(item.ID, Decision{Action: ActionReopen})
		again := report.Items[0]
		offered := append([]string{again.Quote}, again.Rivals(texts)...)
		if slices.Sort(offered); answer != "Gemini" && !reflect.DeepEqual(offered, []string{"GenAI", "genie"}) || report.Open(texts) != 1 {
			t.Errorf("answer %q taken back: offers %q, %d open", answer, offered, report.Open(texts))
		}
	}
}

// A rare word is repaired by context, unless a second recogniser heard it too. Two of
// them do mishear a term alike, but then the recording usually has it elsewhere.
func TestAWordBothRecognisersHearIsLeftAlone(t *testing.T) {
	rare := []string{"The blows grow every night.", "It was not easy at first.", "Thank you very much."}
	known := append(slices.Clone(rare), "Index bloat is not new.", "Then bloat fills the disk.", "So bloat is the word.")
	for name, c := range map[string]struct {
		lines []string
		tools func(m *model, lines []string) Tools
		fixed bool
	}{
		"nobody else listens":              {rare, func(m *model, _ []string) Tools { return m.tools() }, true},
		"the same recogniser again":        {rare, func(m *model, lines []string) Tools { return hearing(m, lines, false) }, true},
		"another one hears it too":         {rare, func(m *model, lines []string) Tools { return hearing(m, lines, true) }, false},
		"another one hears the proposal":   {rare, func(m *model, lines []string) Tools { return hearing(m, lines, true, "blows", "bloat") }, true},
		"the recording has the other word": {known, func(m *model, lines []string) Tools { return hearing(m, lines, true) }, true},
	} {
		m := &model{t: t, reads: replaces("blows", "bloat"), picks: prefers("bloat"), sorts: func(_, _ string) string { return pickOne }}
		result := mustRun(t, cuesOf(c.lines...), english, c.tools(m, c.lines))
		if fixed := result.Texts[1] == "The bloat grow every night."; fixed != c.fixed || len(result.Doubts)+len(result.Names) != 0 {
			t.Errorf("%s: texts %v, doubts %+v, names %+v", name, result.Texts, result.Doubts, result.Names)
		}
		if waiting := len(result.Minor) == 1 && result.Minor[0].Suggestion == "The bloat grow every night."; !c.fixed && (!waiting || len(result.Changes) != 0 || result.Rounds[0].Fixed != 0) {
			t.Errorf("%s: minor %+v, changes %+v, rounds %+v", name, result.Minor, result.Changes, result.Rounds)
		}
	}
}

func TestAGuessTakenBackLeavesNoTrace(t *testing.T) {
	lines := []string{"Blows follow other blows to the hole system.", "It was not easy at first.", "Thank you very much."}
	m := &model{t: t, reads: replaces("blows", "bloat", "Blows", "Bloat", "hole", "whole"), picks: func(a, b, _ string) string {
		if strings.Contains(a, "【bloat】") || strings.Contains(a, "【Bloat】") || strings.Contains(a, "【whole】") {
			return a
		}
		return b
	}}
	result := mustRun(t, cuesOf(lines...), english, hearing(m, lines, true, "hole", "whole"))
	if want := map[int64]string{1: "Blows follow other blows to the whole system."}; !reflect.DeepEqual(result.Texts, want) ||
		len(result.Changes) != 1 || result.Changes[0].To != "whole" || result.Rounds[0].Fixed != 1 {
		t.Errorf("texts %v, changes %+v, rounds %+v", result.Texts, result.Changes, result.Rounds)
	}
}

// Nobody has to notice words of the table, and one place is reason enough to look.
func TestWordsOftenTakenForOthers(t *testing.T) {
	lines := []string{"I asked cloud to write the test.", "It took a minute.", "Our files are in the cloud.", "Then cloud explained the bug.", "Thank you very much."}
	claude := func(a, b, _ string) string { // the judge knows a storage from a colleague
		for _, side := range []string{a, b} {
			if plain := unmark(side); strings.Contains(plain, "Claude") != strings.Contains(plain, "files") {
				return side
			}
		}
		return "?"
	}
	// Both words may be in it, so the question is about the places that look wrong.
	m := &model{t: t, picks: claude}
	result := mustRun(t, cuesOf(lines...), english, m.tools())
	if want := []Name{{Text: "cloud", Spellings: []string{"Claude"}, Cues: []int64{1, 4}, Guess: true, Only: true}}; len(result.Texts)+len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, want) {
		t.Errorf("texts %v, names %+v, doubts %+v", result.Texts, result.Names, result.Doubts)
	}
	// Where a second recogniser hears the word as well, nobody has to.
	m = &model{t: t, picks: claude}
	if result = mustRun(t, cuesOf(lines...), english, hearing(m, lines, true)); len(result.Texts)+len(result.Doubts)+len(result.Names) != 0 || len(result.Minor) != 2 {
		t.Errorf("heard twice: %+v", result)
	}
	// One that hears a third word has a question of its own.
	m = &model{t: t, picks: func(_, _, _ string) string { return "?" }}
	result = mustRun(t, cuesOf(lines...), english, hearing(m, lines, true, "cloud explained", "Clyde explained"))
	if len(result.Texts)+len(result.Names) != 0 || len(result.Doubts) != 1 || result.Doubts[0].Suggestion != "Then Clyde explained the bug." {
		t.Errorf("a third word: texts %v, names %+v, doubts %+v", result.Texts, result.Names, result.Doubts)
	}
	// What another recogniser hears settles its place.
	m = &model{t: t, picks: claude}
	result = mustRun(t, cuesOf(lines...), english, hearing(m, lines, true, "cloud to", "Claude to", "cloud explained", "Claude explained"))
	if want := map[int64]string{1: "I asked Claude to write the test.", 4: "Then Claude explained the bug."}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts) != 0 || len(result.Names) != 0 {
		t.Errorf("heard: texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
	// Where the word fits, nobody is asked.
	m = &model{t: t, picks: prefers("cloud")}
	if result = mustRun(t, cuesOf(lines...), english, m.tools()); len(result.Texts)+len(result.Doubts)+len(result.Names)+len(result.Minor) != 0 {
		t.Errorf("a talk about the cloud: %+v", result)
	}
}

// Where only one of two words makes sense, the judge goes by the sentence and nobody is
// asked, although another recogniser makes the same mistake.
func TestTheSentenceTellsWhichWordWasSaid(t *testing.T) {
	lines := []string{"We keep it in the cash.", "It took a minute.", "You can pay in cash.", "Clear the cash first.", "Thank you very much."}
	money := func(a, b, _ string) string {
		for _, side := range []string{a, b} {
			if plain := unmark(side); strings.Contains(plain, "cache") != strings.Contains(plain, "pay") {
				return side
			}
		}
		return "?"
	}
	want := map[int64]string{1: "We keep it in the cache.", 4: "Clear the cache first."}
	for name, listen := range map[string]func(m *model) Tools{
		"nobody listens": (*model).tools,
		"heard the same": func(m *model) Tools { return hearing(m, lines, true) },
	} {
		m := &model{t: t, picks: money}
		result := mustRun(t, cuesOf(lines...), english, listen(m))
		if !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
			t.Errorf("%s: texts %v, doubts %+v, names %+v", name, result.Texts, result.Doubts, result.Names)
		}
		// One look at each place is enough, however many rounds there are.
		asked := 0
		for _, prompt := range m.prompts {
			asked += strings.Count(prompt, "pay in 【cash】")
		}
		if asked != 2 {
			t.Errorf("%s: asked %d times about a word that is right", name, asked)
		}
	}
}

func TestTermsEveryRecogniserGetsWrong(t *testing.T) {
	lines := []string{"We run it on Cooper Netties.", "And cooper-netties' limits, cooper netties's quirks.", "我們用 cooper netties 部署。", "Thank you, Cooper. Netties are here."}
	want := map[int64]string{1: "We run it on Kubernetes.", 2: "And Kubernetes' limits, Kubernetes's quirks.", 3: "我們用 Kubernetes 部署。"}
	m := &model{t: t}
	cues := cuesOf(lines...)
	result := mustRun(t, cues, english, m.tools())
	if !reflect.DeepEqual(result.Texts, want) || len(result.Changes) != 4 || result.Rounds[0].Fixed != 4 || len(result.Doubts)+len(result.Names) != 0 {
		t.Fatalf("texts %v, changes %+v, rounds %+v", result.Texts, result.Changes, result.Rounds)
	}
	for _, prompt := range m.prompts {
		if strings.Contains(strings.ToLower(prompt), "on cooper netties") {
			t.Fatal("a reader still sees the wrong words")
		}
	}
	// The owner may know better.
	report := NewReport(cues, english, false, nil, result)
	texts := textsOf(cues, result.Texts)
	if after := answered(t, report, report.Items[0].ID, Decision{Action: ActionRevert}, texts); after[1] != lines[0] {
		t.Errorf("taken back: %v", after)
	}
	result = mustRun(t, cues, Options{Rounds: 7, Language: "en", Decided: map[int64]bool{1: true}}, m.tools())
	if _, changed := result.Texts[1]; changed {
		t.Errorf("a decided line became %q", result.Texts[1])
	}
}

// The table is for English terms, and the owner knows better which words there are.
func TestTheTableDoesNotApplyEverywhere(t *testing.T) {
	romanian := slices.Repeat([]string{"principiul antropic spune că universul pare făcut pentru noi", "și asta ne place"}, 10)
	owner := func(term string) Options {
		return Options{Rounds: 7, Language: "en", Terms: []ai.GlossaryTerm{{Source: term, Target: term}}}
	}
	for name, c := range map[string]struct {
		lines   []string
		options Options
		want    string // of the first line, when it changes
	}{
		"English":          {[]string{"We asked Antropic about it."}, english, "We asked Anthropic about it."},
		"another language": {romanian, Options{Rounds: 7}, ""},
		"Chinese":          {slices.Repeat([]string{"我們問過 Antropic 這件事"}, 20), Options{Rounds: 7, Language: "zh"}, "我們問過 Anthropic 這件事"},
		"the owner's term": {[]string{"We asked Antropic about it."}, owner("Antropic"), ""},
		"a real word":      {[]string{"Pay the cash into it.", "I saw it."}, english, "Pay the cache into it."},
		"the owner's word": {[]string{"Pay the cash into it.", "I saw it."}, owner("Cash"), ""},
		"one word divided": {[]string{"Era o lama no caminho."}, english, ""},
		"a phrase joined":  {[]string{"SuperBase has it."}, english, "Supabase has it."},
	} {
		m := &model{t: t, picks: prefers("cache", "Supabase")}
		result := mustRun(t, cuesOf(c.lines...), c.options, m.tools())
		if result.Texts[1] != c.want || len(result.Doubts)+len(result.Names) != 0 {
			t.Errorf("%s: texts %v, doubts %+v, names %+v", name, result.Texts, result.Doubts, result.Names)
		}
	}
	// Nor does anybody ask about a word of the owner's that a model takes for another one.
	m := &model{t: t, reads: replaces("genie", "GenAI", "Genie", "GenAI"), picks: prefers("GenAI")}
	if result := mustRun(t, cuesOf(wishes...), owner("genie"), m.tools()); len(result.Texts)+len(result.Doubts)+len(result.Names)+len(result.Minor) != 0 {
		t.Errorf("the owner's genie: %+v", result)
	}
	// A person keeps his name.
	m = &model{t: t, people: []string{"Jason"}, picks: prefers("JSON")}
	if result := mustRun(t, cuesOf("Jason wrote the parser.", "It took a day.", "Thank you Jason."), english, m.tools()); len(result.Texts) != 0 {
		t.Errorf("the person: %v", result.Texts)
	}
}

func TestConfusionsAreConsistent(t *testing.T) {
	seen := map[string]string{}
	for line := range strings.Lines(confusionFile + chineseConfusionFile) {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if strings.HasPrefix(line, "#") || len(fields) < 3 {
			continue
		}
		if !slices.Contains([]string{noWords, oneFits, bothFit}, fields[2]) {
			t.Errorf("what does %q mean?", line)
		}
		for longer := range strings.SplitSeq(strings.Join(fields[3:], "|"), "|") {
			if !slices.ContainsFunc(strings.Split(fields[1], "|"), func(wrong string) bool { return strings.Contains(longer, wrong) }) && len(fields) > 3 {
				t.Errorf("%q has none of the wrong words: %s", longer, fields[1])
			}
		}
	}
	all := (&run{chinese: true}).table()
	if overruled := len(confusions) + len(chineseConfusions) - len(all); overruled != 2 {
		t.Errorf("the Chinese table overrules %d rows of the other one", overruled)
	}
	for _, c := range all {
		if c.right == "" || len(c.key) < 3 || c.key == squash(c.right) {
			t.Errorf("%q for %q is no confusion", c.wrong, c.right)
		}
		if other, twice := seen[c.key]; twice {
			t.Errorf("%q stands for %s and for %s", c.wrong, other, c.right)
		}
		seen[c.key] = c.right
		if text, changed := known(all, c.right); len(changed) > 0 {
			t.Errorf("%s itself becomes %s", c.right, text)
		}
		if _, changed := known(all, c.wrong); c.kind != noWords && len(changed) > 0 {
			t.Errorf("%q may be right, but a part of it is replaced", c.wrong)
		}
		if alikeness := soundAlike(c.wrong, c.right); c.kind == bothFit && alikeness >= homophone {
			t.Errorf("nobody can hear whether it was %q or %s", c.wrong, c.right)
		}
	}
}

func TestSpells(t *testing.T) {
	for _, c := range []struct {
		words, text string
		want        bool
	}{
		{"GenAI", "we use Gen AI here", true}, {"Gen AI", "GenAI's tools", true}, {"genie", "The Genie's lamp", true}, {"genie", "all the genies", false},
		{"multi-head", "a multi head attention", true}, {"pass", "it is passing", false}, {"art", "a new start", false},
	} {
		if got := spells(c.words, c.text); got != c.want {
			t.Errorf("spells(%q, %q) = %v", c.words, c.text, got)
		}
	}
}
