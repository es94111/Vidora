package proofread

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The recognisers write VAH three times, so the talk has it. Both drop its A in the fourth cue,
// and one of them in the seventh.
var (
	profile  = []string{"上緣叫 VAH。", "看 VAH 的位置。", "突破 VAH 就做多。", "價格被 V H 擋住。", "跌破 BAL 再做空。", "下緣叫 VAL。", "週線的 V H 也一樣。"}
	letters7 = []string{"上緣叫 VAH。", "看 VAH 的位置。", "突破 VAH 就做多。", "價格被 V H 擋住。", "跌破 BAL 再做空。", "下緣叫 VAL。", "週線的 VAH 也一樣。"}
)

func TestLettersBothRecognisersDropAreRestored(t *testing.T) {
	m := &model{t: t, terms: []string{"VAH", "VAL"}, reads: replaces("V H", "VAH"), picks: prefers("被 VAH", "的 VAH 也")}
	result := mustRun(t, cuesOf(profile...), Options{Rounds: 7}, hearing(m, letters7, true))
	if want := map[int64]string{4: "價格被 VAH 擋住。", 7: "週線的 VAH 也一樣。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts) != 0 {
		t.Fatalf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
	// Both may lose the letter at both places. That the reader noticed it before anybody listened,
	// and never again, makes no difference.
	reads, seen := m.reads, map[string]bool{}
	m.reads = func(round int, text, heard string) string {
		if seen[text] {
			return ""
		}
		seen[text] = true
		return reads(round, text, heard)
	}
	if result = mustRun(t, cuesOf(profile...), Options{Rounds: 7}, hearing(m, profile, true)); len(result.Texts) != 2 || len(result.Doubts) != 0 {
		t.Fatalf("heard twice: %v, doubts %+v", result.Texts, result.Doubts)
	}
	m.reads = reads
	// Where both hear V H again and again, it is another thing.
	often := append(slices.Clone(profile), "日線的 V H 不同。", "月線的 V H 更高。")
	if result = mustRun(t, cuesOf(often...), Options{Rounds: 7}, hearing(m, often, true)); len(result.Texts) != 0 {
		t.Fatalf("heard all the time: %v", result.Texts)
	}
	// The judge has to see it that way too.
	m.picks = prefers("被 V H", "的 V H")
	if result = mustRun(t, cuesOf(profile...), Options{Rounds: 7}, hearing(m, letters7, true)); len(result.Texts) != 0 {
		t.Fatalf("against the judge: %v", result.Texts)
	}
}

func TestAbbreviationOfTheTalkReplacesOneItDoesNotHave(t *testing.T) {
	talk := []string{"這套 PBD 策略很有名。", "PBD 分成三種。", "先看 PBD 的形態。", "他用的 PPT 策略。", "今天就到這裡。"}
	run := func(heard string, terms ...string) *Result {
		m := &model{t: t, terms: terms, reads: replaces("PPT", "PBD"), picks: prefers("用的 PBD")}
		return mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.listening("這套PBD策略很有名PBD分成三種先看PBD的形態他用的"+heard+"策略今天就到這裡"))
	}
	if result := run("PVD", "PBD 策略"); result.Texts[4] != "他用的 PBD 策略。" {
		t.Errorf("heard as PVD: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	// Slides may come up in this talk as well.
	if result := run("PPT", "PBD 策略", "PPT"); len(result.Texts) != 0 || len(result.Doubts) != 0 {
		t.Errorf("two terms: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// Both fit the sentence and the second recogniser hears the other one, so a person decides.
func TestUndecidedAbbreviationIsAskedAbout(t *testing.T) {
	talk := []string{"上緣叫 VAH。", "VAH 在上面。", "下緣叫 VAL。", "VAL 在下面。", "碰到 VAL 才加碼。", "VAH 和 VAL 都要看。"}
	for heard, asked := range map[string]int{"VH": 1, "VAL": 0} {
		second := slices.Clone(talk)
		second[4] = "碰到 " + heard + " 才加碼。"
		m := &model{t: t, terms: []string{"VAH", "VAL"}, reads: replaces("碰到 VAL", "碰到 VAH")}
		if result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, second, true)); len(result.Texts) != 0 || len(result.Doubts) != asked {
			t.Errorf("heard %s: texts %v, doubts %+v, minor %+v", heard, result.Texts, result.Doubts, result.Minor)
		}
	}
	// BAL is no abbreviation of this talk, so what was heard decides.
	first := slices.Clone(talk)
	first[4] = "碰到 BAL 才加碼。"
	for heard, want := range map[string]int{"VAL": 1, "BAL": 0} {
		second := slices.Clone(talk)
		second[4] = "碰到 " + heard + " 才加碼。"
		m := &model{t: t, terms: []string{"VAH", "VAL"}, reads: replaces("碰到 BAL", "碰到 VAL")}
		if result := mustRun(t, cuesOf(first...), Options{Rounds: 7}, hearing(m, second, true)); len(result.Texts) != want {
			t.Errorf("BAL heard as %s: texts %v, doubts %+v, minor %+v", heard, result.Texts, result.Doubts, result.Minor)
		}
	}
}

// What the second recogniser has left of an abbreviation stands for the whole one, where the
// transcript has another one, it may be no other and it is none of the talk itself.
func TestGarbledLettersStandForTheWholeAbbreviation(t *testing.T) {
	lines := [][2]string{{"看 VAH 和 VAL。", ""}, {"VAH 在上，VAL 在下。", ""}, {"從 VAH 到 VAL。", ""}, {"PBD 策略。", ""}, {"用 PBD 進場。", ""}, {"PBD 有三種。", ""}, {"SOP 一次。", ""}, {"PD 是別的。", ""}, {"PD 很少見。", ""}, {"再說 PD。", ""}}
	r := ears(Options{Theme: "PVT 圖"}, []string{"VAH", "VAL", "PBD 策略", "SOP"}, lines...)
	for _, c := range [][3]string{
		{"碰到 VAL 才行。", "碰到 V H 才行。", "碰到 VAH 才行。"}, {"碰到 VAL 才行。", "碰到 VA 才行。", "碰到 VA 才行。"}, {"碰到 VAL 才行。", "碰到那裡才行。", "碰到那裡才行。"},
		{"這是 SOP 策略。", "這是 PPT 策略。", "這是 PBD 策略。"}, {"這是 PPT 策略。", "這是 PPT 策略。", "這是 PPT 策略。"}, {"這是 SOP 策略。", "這是 PVT 策略。", "這是 PVT 策略。"},
		{"這是 SOP 策略。", "這是 PD 策略。", "這是 PD 策略。"},                                                                              // the talk has it
		{"照 VAL 做。", "照 SP 做。", "照 SP 做。"},                                                                                    // SOP is said too seldom to be known
		{"碰到那裡才行。", "碰到 VH 才行。", "碰到 VH 才行。"},                                                                                 // it may be what was said there
		{"When I came to the U.S. I thing so.", "When I came to the U.S. I think so.", "When I came to the U.S. I think so."}, // nothing to complete
	} {
		if got := r.meant(c[0], c[1]); got != c[2] {
			t.Errorf("%s, heard %s: %s, want %s", c[0], c[1], got, c[2])
		}
	}
	r.tools.Independent = false
	if got := r.meant("碰到 VAL 才行。", "碰到 VH 才行。"); got != "碰到 VH 才行。" {
		t.Errorf("one recogniser: %s", got)
	}
	talk := []string{"上緣叫 VAH。", "VAH 在上面。", "下緣叫 VAL。", "VAL 在下面。", "碰到 VAL 才加碼。", "VAH 和 VAL 都要看。"}
	second := slices.Clone(talk)
	second[4] = "碰到 VH 才加碼。"
	m := &model{t: t, terms: []string{"VAH", "VAL"}, picks: prefers("碰到 VAH")}
	if result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, second, true)); result.Texts[5] != "碰到 VAH 才加碼。" || len(result.Texts) != 1 || !result.Changes[0].Heard {
		t.Errorf("nobody noticed: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestSecondHearingChoosesBetweenTwoAbbreviations(t *testing.T) {
	talk := []string{"上緣叫 VAH。", "VAH 在上面。", "下緣叫 VAL。", "VAL 在下面。", "碰到 VAL 才加碼。", "VAH 和 VAL 都要看。"}
	for heard, want := range map[string]map[int64]string{"VH": {5: "碰到 VAH 才加碼。"}, "VAL": {}} {
		m := &model{t: t, terms: []string{"VAH", "VAL"}, reads: replaces("碰到 VAL", "碰到 VAH"), picks: prefers("碰到 VAH")}
		result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.listening("上緣叫VAH VAH在上面下緣叫VAL VAL在下面碰到"+heard+"才加碼VAH和VAL都要看"))
		if !reflect.DeepEqual(result.Texts, want) {
			t.Errorf("heard %s: texts %v, doubts %+v, minor %+v", heard, result.Texts, result.Doubts, result.Minor)
		}
	}
}

func TestSpelt(t *testing.T) {
	for words, want := range map[string]string{"VAH": "VAH", "V H": "VH", "V.A.L.": "VAL", "V": "V", "A L": "AL", "Lean": "", "GPT4": "", "VAH 和": "", "": "", "PBDXYZ": ""} {
		if got := spelt(words); got != want {
			t.Errorf("spelt(%q) = %q, want %q", words, got, want)
		}
	}
}

// 低 is how D sounds. The second recogniser hears the D twice and falls for it once.
func TestMishearingProvenElsewhereStands(t *testing.T) {
	talk := []string{"當前是低形態。", "這種低形態要避開。", "看到低形態就放棄。", "這裡也是低形態。", "今天就到這裡。"}
	m := &model{t: t, terms: []string{"D 形態"}, reads: replaces("低形態", "D 形態"), picks: prefers("D 形態")}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.listening("當前是D形態這種D形態要避開看到D形態就放棄這裡也是低形態今天就到這裡"))
	for cue, want := range map[int64]string{1: "當前是D 形態。", 2: "這種D 形態要避開。", 3: "看到D 形態就放棄。", 4: "這裡也是D 形態。"} {
		if result.Texts[cue] != want {
			t.Errorf("cue %d: %q, doubts %+v", cue, result.Texts[cue], result.Doubts)
		}
	}
}

// The judge finds D at most places and hesitates at one, where the second recogniser hears it too.
func TestMishearingSettledElsewhereIsRepaired(t *testing.T) {
	all := []string{"當前是低形態。", "這種低形態要避開。", "看到低形態就放棄。", "行情不是低形態。", "週線有低形態。", "日線是低形態。", "價格在低點。"}
	for name, c := range map[string]struct {
		first  []string
		unsure []string // where the judge keeps what stands there
		want   int
	}{
		"at one place":      {all, []string{"不是"}, 6},
		"not heard there":   {append(slices.Clone(all), "最後的低形態呢？"), []string{"最後"}, 6},
		"at more than half": {all, []string{"不是", "看到", "這種", "當前"}, 2},
		"at half of them":   {all, []string{"不是", "看到", "這種"}, 3},
		"too few places":    {all[:3], []string{"看到"}, 2},
		"mostly 低 in both":  {append(slices.Clone(all), "低點之後。", "跌到低點。", "最低點。", "低點附近。", "低點支撐。"), []string{"不是"}, 5},
	} {
		first, second := c.first, []string{}
		for _, line := range first {
			if !strings.Contains(line, "最後") {
				line = strings.ReplaceAll(line, "低形態", "D 形態")
			}
			second = append(second, line)
		}
		m := &model{t: t, terms: []string{"D 形態"}, reads: replaces("低形態", "D 形態"), picks: func(a, b, heard string) string {
			if slices.ContainsFunc(c.unsure, func(words string) bool { return strings.Contains(a, words) }) {
				return "?"
			}
			return prefers("D 形態")(a, b, heard)
		}}
		result := mustRun(t, cuesOf(first...), Options{Rounds: 7}, hearing(m, second, true))
		if len(result.Texts) != c.want || result.Texts[7] != "" {
			t.Errorf("%s: texts %v, doubts %+v", name, result.Texts, result.Doubts)
		}
	}
}

func TestHomophonesAreForTheSentenceToTell(t *testing.T) {
	talk := []string{"Has anyone been to Tainan?", "Yes, I have two.", "Then we read a little pros.", "Thank you."}
	m := &model{t: t, reads: replaces("have two", "have too", "little pros", "little prose"), picks: prefers("have too", "little prose")}
	result := mustRun(t, cuesOf(talk...), english, m.listening("Has anyone been to Tainan? Yes, I have two. Then we read a little pros. Thank you."))
	if want := map[int64]string{2: "Yes, I have too.", 3: "Then we read a little prose."}; !reflect.DeepEqual(result.Texts, want) {
		t.Fatalf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
	for _, pair := range [][2]string{{"two", "too"}, {"Pros", "prose"}, {"agent's", "agents"}, {"their", "There"}, {"principal", "principle"}} {
		if !sameSound(pair[0], pair[1]) || soundAlike(pair[0], pair[1]) != 1 {
			t.Errorf("%v sound the same", pair)
		}
	}
	for _, pair := range [][2]string{{"grow", "grows"}, {"lit", "lint"}, {"it", "its"}, {"we're", "were"}, {"", ""}} {
		if sameSound(pair[0], pair[1]) {
			t.Errorf("%v do not sound the same", pair)
		}
	}
}

// Each recogniser writes its own small words, and grammar speaks for either.
func TestSmallEnglishWordsNeedBothSides(t *testing.T) {
	talk := []string{"When you rest first you notice more.", "The soup my brothers cook taste of garlic.", "We are opening a second shop.", "Thank you."}
	heard := "When you rest first you'll notice more. The soup my brothers cook taste of garlic. We're opening a second shop. Thank you."
	m := &model{t: t, reads: replaces("cook taste", "cook tastes"), picks: prefers("cook tastes", "we're", "We're")}
	if result := mustRun(t, cuesOf(talk...), english, m.listening(heard)); len(result.Texts) != 0 || len(result.Doubts) != 0 {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	m.picks = prefers("you'll notice")
	if result := mustRun(t, cuesOf(talk...), english, m.listening(heard)); result.Texts[1] != "When you rest first you'll notice more." || len(result.Texts) != 1 {
		t.Fatalf("both sides: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	// Who is spoken about changes the meaning, and the first recogniser hears it better.
	m = &model{t: t, reads: replaces("her process", "our process"), picks: prefers("our process")}
	if result := mustRun(t, cuesOf("She showed us her process.", "Thank you."), english, m.listening("She showed us our process. Thank you.")); len(result.Texts) != 0 || len(result.Doubts) != 0 {
		t.Fatalf("another person: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	for pair, want := range map[[2]string]bool{{"her", "our"}: true, {"you", "you'll"}: false, {"it's", "he's"}: true, {"the", "their"}: false, {"their", ""}: false} {
		if got := (hunk{from: pair[0], to: pair[1]}).otherPerson(); got != want {
			t.Errorf("%v: another person %v, want %v", pair, got, want)
		}
	}
	// Whether something is denied is not a small word, and neither is how many there are.
	for pair, want := range map[[2]string]bool{{"can", "can't"}: false, {"30", "30s"}: false, {"one", "the one"}: true, {"you", "you'll"}: true, {"minima", "minimas"}: true, {"lit", "lint"}: false, {"plan", "plane"}: false, {"the", ""}: true} {
		if got := (hunk{from: pair[0], to: pair[1]}).little(); got != want {
			t.Errorf("%v: little %v, want %v", pair, got, want)
		}
	}
	// Grammar alone does not change what both heard, also when it is noticed later on.
	m = &model{t: t, picks: prefers("cook tastes"), reads: func(round int, text, heard string) string {
		if round < 2 {
			return ""
		}
		return replaces("cook taste", "cook tastes")(round, text, heard)
	}}
	if result := mustRun(t, cuesOf(talk...), english, hearing(m, talk, true)); len(result.Texts) != 0 || len(result.Doubts)+len(result.Minor) != 0 {
		t.Fatalf("noticed later: texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
	// One recogniser alone has nobody to agree with, so there the judge decides.
	m = &model{t: t, reads: replaces("her process", "our process"), picks: prefers("our process")}
	alone := []string{"She showed us her process.", "Thank you."}
	if result := mustRun(t, cuesOf(alone...), english, hearing(m, alone, false)); len(result.Texts) != 1 {
		t.Fatalf("one recogniser: texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
}

// ears is a run in which the second recogniser wrote these lines for the talk.
func ears(options Options, terms []string, pairs ...[2]string) *run {
	r := &run{options: options, tools: Tools{Independent: true}, at: map[int64]int{}, chinese: options.Language != "en",
		state: &State{Heard: map[int64]string{}, Listened: map[int64]int{}, Texts: map[int64]string{}}}
	for i, pair := range pairs {
		r.cues = append(r.cues, Cue{ID: int64(i + 1), Text: pair[0]})
		r.at[int64(i+1)], r.state.Heard[int64(i+1)] = i, pair[1]
	}
	for _, name := range terms {
		r.state.Terms = append(r.state.Terms, term{Term: name})
	}
	r.index()
	return r
}

func TestWhichAbbreviationsATalkHas(t *testing.T) {
	said := func(first, second string) [2]string {
		if second != "" {
			second = "這裡看 " + second + " 的位置"
		}
		return [2]string{"這裡看 " + first + " 的位置", second}
	}
	three := [][2]string{said("VAH", "VAH"), said("VAH", "VAH"), said("VAH", "")}
	for name, c := range map[string]struct {
		theme         string
		terms         []string
		from          string
		places        [][2]string
		own, expected bool
	}{
		"both hear it":              {from: "MA", places: [][2]string{said("MA", "MA"), said("MA", "MA")}, expected: true},
		"both hear it all the time": {from: "MA", places: [][2]string{said("MA", "MA"), said("MA", "MA"), said("MA", "MA")}, own: true},
		"one of them hears it":      {from: "VH", places: [][2]string{said("VH", "VH"), said("VH", "VAH"), said("VH", "VAH")}, expected: true},
		"half of the time":          {from: "VH", places: [][2]string{said("VH", "VH"), said("VH", "VAH")}, expected: true},
		"the overview lists it":     {from: "VAL", terms: []string{"VAL 線"}, places: [][2]string{said("VAL", "VAH"), said("VAL", "VAH")}, own: true},
		"the title has it":          {from: "VAL", theme: "VAL 怎麼看", places: [][2]string{said("VAL", "VAH"), said("VAL", "VAH")}, own: true},
		"nobody listened yet":       {from: "VH", places: [][2]string{said("VH", ""), said("VH", "")}, expected: true},
		"nobody listened, thrice":   {from: "VH", places: [][2]string{said("VH", ""), said("VH", ""), said("VH", "")}, own: true, expected: true},
		"it rhymes":                 {from: "BAH", places: [][2]string{said("BAH", "BAH"), said("BAH", "BAH")}, expected: true},
		"it rhymes all the time":    {from: "BAH", places: [][2]string{said("BAH", "BAH"), said("BAH", "BAH"), said("BAH", "BAH")}, own: true},
		"it rhymes, heard once":     {from: "BAH", places: [][2]string{said("BAH", "BAH"), said("BAH", ""), said("BAH", "")}, own: true, expected: true},
		"it rhymes, heard as VAH":   {from: "BAH", places: [][2]string{said("BAH", "VAH"), said("BAH", ""), said("BAH", "")}, expected: true},
	} {
		r := ears(Options{Theme: c.theme}, append([]string{"VAH"}, c.terms...), append(slices.Clone(three), c.places...)...)
		if own, expected := r.own(c.from, "VAH"), r.expected(hunk{from: c.from, to: "VAH"}); own != c.own || expected != c.expected {
			t.Errorf("%s: own %v, expected %v", name, own, expected)
		}
		r.tools.Independent = false
		if r.expected(hunk{from: c.from, to: "VAH"}) {
			t.Errorf("%s: expected by one recogniser", name)
		}
	}
	// It takes the recognisers and the overview to know an abbreviation nobody wrote down.
	for name, c := range map[string]struct {
		terms  []string
		places [][2]string
		want   bool
	}{"known": {[]string{"VAH"}, three, true}, "seldom": {[]string{"VAH"}, three[1:], false}, "not listed": {nil, three, false}} {
		r := ears(Options{}, c.terms, append(slices.Clone(c.places), said("BAH", ""))...)
		admitted, _ := r.abbreviation(int64(len(r.cues)), compare(r.cues[len(r.cues)-1].Text, "這裡看 VAH 的位置"), hunk{from: "BAH", to: "VAH"}, pickNew)
		if admitted != c.want {
			t.Errorf("%s: admitted %v", name, admitted)
		}
	}
	// What both heard here stays, and so does what nobody listened to, except for garbled letters.
	for from, want := range map[string]bool{"VH": true, "BAH": true, "BH": true, "PVD": false, "V": false, "VAHS": false, "SOP": false} {
		for _, second := range []string{from, ""} {
			r := ears(Options{}, []string{"VAH"}, append(slices.Clone(three), said(from, "VAH"), said(from, second))...)
			admitted, _ := r.abbreviation(5, compare(r.cues[4].Text, "這裡看 VAH 的位置"), hunk{from: from, to: "VAH"}, pickNew)
			if admitted != want {
				t.Errorf("%s, heard %q: admitted %v", from, second, admitted)
			}
		}
	}
}

func TestGarbles(t *testing.T) {
	for pair, want := range map[[2]string]bool{
		{"VH", "VAH"}: true, {"AL", "VAL"}: true, {"BH", "VAH"}: true, {"PPT", "PBD"}: true, {"PVD", "PBD"}: true, {"IT", "HIV"}: true,
		{"VAL", "VAH"}: false, {"V", "VAH"}: false, {"TV", "COVID"}: false, {"H", "AH"}: false, {"VAHS", "VAH"}: false, {"SOP", "PBD"}: false,
	} {
		if got := garbles(pair[0], pair[1]); got != want {
			t.Errorf("%s for %s: %v", pair[0], pair[1], got)
		}
	}
}

func TestProvenMishearing(t *testing.T) {
	d, low := "當前是 D 形態", "當前是低形態"
	for name, c := range map[string]struct {
		places [][2]string
		want   bool
	}{
		"mostly heard otherwise": {[][2]string{{low, d}, {low, d}, {low, low}}, true},
		"heard otherwise once":   {[][2]string{{low, d}, {"今天就到這裡", "今天就到這裡"}}, false},
		"as often as not":        {[][2]string{{low, d}, {low, d}, {low, low}, {low, low}}, false},
	} {
		r := ears(Options{}, nil, c.places...)
		if got := r.proven("低", "D"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
		if r.tools.Independent = false; r.proven("低", "D") {
			t.Errorf("%s: proven by one recogniser", name)
		}
	}
	// Whoever listens again may change it.
	r := ears(Options{}, nil, [2]string{low, d}, [2]string{low, ""})
	r.cues[1].StartMS, r.cues[1].EndMS = 4000, 8000
	if r.proven("低", "D") {
		t.Error("proven at one place")
	}
	if r.assign(Clip{StartMS: 4000, EndMS: 8000}, d); !r.proven("低", "D") {
		t.Errorf("heard since: %v", r.state.Heard)
	}
}

// The title has AI, and both recognisers wrote SI. The letters are not the same, so somebody has
// to listen, and that they heard it alike does not make the question go away.
func TestExpectedAbbreviationIsAskedAbout(t *testing.T) {
	talk := []string{"I work at Acme SI.", "Can I see hands?", "Thank you."}
	for name, noticed := range map[string]int{"before anybody listened": 1, "afterwards": 2, "only once": 1} {
		seen := 0
		m := &model{t: t, picks: prefers("Acme AI"), reads: func(round int, text, heard string) string {
			if round != noticed || name == "only once" && seen > 0 {
				return ""
			}
			next := replaces("Acme SI", "Acme AI")(round, text, heard)
			if next != "" {
				seen++
			}
			return next
		}}
		result := mustRun(t, cuesOf(talk...), Options{Rounds: 7, Language: "en", Theme: "How AI writes code"}, m.listening("I work at Acme SI. Can I see hands? Thank you."))
		if len(result.Texts) != 0 || len(result.Doubts) != 1 || result.Doubts[0].Suggestion != "I work at Acme AI." {
			t.Fatalf("noticed %s: texts %v, doubts %+v, minor %+v", name, result.Texts, result.Doubts, result.Minor)
		}
	}
}

// Two ways to write the same words are nothing to repair and nothing to ask about.
func TestSameWordsWrittenAnotherWay(t *testing.T) {
	for from, to := range map[string]string{
		"seventy percent": "70%", "eleven thousand": "11,000", "twenty five": "25", "ninety-nine": "99", "Twenty-five percent": "25%", "三 D": "3D", "three million": "3,000,000", "the minus ninth": "the minus 9th",
		"we are": "we're", "it's": "it is", "cannot": "can't", "don't": "do not", "a2": "a two", "OK": "okay",
	} {
		if !(hunk{from: from, to: to}).trifling() || !(hunk{from: to, to: from}).trifling() {
			t.Errorf("%q and %q are the same words: %q, %q", from, to, inFull(from), inFull(to))
		}
	}
	for from, to := range map[string]string{
		"seventy percent": "17%", "ninety-nine": "90", "well-known": "well", "eleven thousand": "11", "fifteen": "50", "twenty five": "20", "can": "can't", "we are": "we were", "two hundred": "200%", "ten six": "16", "三千": "三萬",
	} {
		if (hunk{from: from, to: to}).trifling() {
			t.Errorf("%q and %q are not the same: %q", from, to, inFull(from))
		}
	}
}
