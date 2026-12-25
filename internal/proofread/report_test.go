package proofread

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func textsOf(cues []Cue, changed map[int64]string) map[int64]string {
	texts := map[int64]string{}
	for _, cue := range cues {
		texts[cue.ID] = cue.Text
		if text, ok := changed[cue.ID]; ok {
			texts[cue.ID] = text
		}
	}
	return texts
}

func TestReportFollowsTheTranscript(t *testing.T) {
	cues := cuesOf("這就是過渡擬合。", "請國漢說明 secure learn。", "謝謝國漢。", "我們下週見。")
	options := Options{Rounds: 7, Decided: map[int64]bool{4: true}}
	report := NewReport(cues, options, true, nil, &Result{
		Texts:   map[int64]string{1: "這就是過度擬合。"},
		Changes: []Change{{Cue: 1, Round: 1, From: "渡", To: "度"}},
		Doubts:  []Doubt{{Cue: 2, Quote: "secure learn", Before: cues[1].Text, Suggestion: "請國漢說明 scikit-learn。"}},
		Names:   []Name{{Text: "國漢", Cues: []int64{2, 3}}},
	})
	kinds := map[string]Item{}
	for _, item := range report.Items {
		kinds[item.Kind] = item
	}
	texts := textsOf(cues, map[int64]string{1: "這就是過度擬合。"})
	check := func(when string, want map[string]string, open int) {
		t.Helper()
		for kind, status := range want {
			if got := report.Status(*report.Find(kinds[kind].ID), texts); got != status {
				t.Errorf("%s: %s is %q, want %q", when, kind, got, status)
			}
		}
		if got := report.Open(texts); got != open {
			t.Errorf("%s: %d open, want %d", when, got, open)
		}
	}
	check("after the run", map[string]string{KindChange: StatusApplied, KindDoubt: StatusOpen, KindName: StatusOpen}, 2)
	if got := report.Decided(texts); !reflect.DeepEqual(got, map[int64]bool{4: true}) {
		t.Fatalf("decided = %v", got)
	}

	texts[1] = cues[0].Text
	texts[2], texts[3] = "請柏翰說明 secure learn。", "謝謝柏翰。"
	check("after editing", map[string]string{KindChange: StatusReverted, KindDoubt: StatusOpen, KindName: StatusEdited}, 1)
	if got := report.Find(kinds[KindDoubt].ID).Suggested(texts[2]); got != "請柏翰說明 scikit-learn。" {
		t.Fatalf("the suggestion became %q", got)
	}
	if got := report.Find(kinds[KindDoubt].ID).Suggested("改寫過的句子"); got != "" {
		t.Fatalf("a suggestion for text that is gone: %q", got)
	}
	report.Find(kinds[KindDoubt].ID).Kept = true
	check("after confirming", map[string]string{KindDoubt: StatusKept}, 0)
	if got := report.Decided(texts); !reflect.DeepEqual(got, map[int64]bool{1: true, 2: true, 3: true, 4: true}) {
		t.Fatalf("decided = %v", got)
	}

	delete(texts, 1)
	check("after deleting the cue", map[string]string{KindChange: ""}, 0)
}

func TestReportOfAnEarlierReleaseStaysReadable(t *testing.T) {
	stored := `{"limit":7,"stopped":"limit","start_sound":90.5,"rounds":[{"round":1,"fixed":2,"tidied":0,"refused":1,"listened":3,"studied":2,"doubts":1,"sound":99}],
		"heard_ms":9000,"clips":3,"independent":true,"cues":{"1":"` + digestOf("這就是過度擬合。") + `","2":"` + digestOf("請國漢說明。") + `"},"settled":[],"names":["雅婷"],
		"items":[{"id":"a","kind":"change","cue":1,"before":"這就是過渡擬合。","after":"這就是過度擬合。","edits":[{"round":1,"from":"渡","to":"度","reason":"同音","heard":true}]},
			{"id":"b","kind":"doubt","cue":2,"before":"請國漢說明。","quote":"說明","suggestion":"請國漢說話。"}]}`
	report := &Report{}
	if err := json.Unmarshal([]byte(stored), report); err != nil {
		t.Fatal(err)
	}
	texts := map[int64]string{1: "這就是過度擬合。", 2: "請國漢說明。"}
	if report.Open(texts) != 1 || report.Status(report.Items[0], texts) != StatusApplied || report.Items[1].Minor || report.Items[1].Apart {
		t.Fatalf("report = %+v", report)
	}
}

func TestRepairsKeepsWordsWorthRepeating(t *testing.T) {
	got := Repairs("請國漢說明怎麼在扣八上安裝漢測試", "請柏翰說明怎麼在 Kubernetes 上安裝和測試")
	if want := []Pair{{"國漢", "柏翰"}, {"扣八", "Kubernetes"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pairs = %+v", got)
	}
}

func TestDecisionsRewriteTheTranscript(t *testing.T) {
	cues := cuesOf("這就是過渡擬合。", "請國漢說明 secure learn。", "secure learn 由國漢負責。", "他說設成點一。", "一切順利。")
	report := NewReport(cues, Options{Rounds: 7}, true, nil, &Result{
		Texts:   map[int64]string{1: "這就是過度擬合。"},
		Changes: []Change{{Cue: 1, Round: 1, From: "渡", To: "度"}},
		Doubts: []Doubt{{Cue: 2, Quote: "secure learn", Before: cues[1].Text, Suggestion: "請國漢說明 scikit-learn。", Also: []int64{3}},
			{Cue: 4, Quote: "點一", Before: cues[3].Text}},
		Names: []Name{{Text: "國漢", Cues: []int64{2, 3}}},
	})
	item := func(kind string, cue int64) Item {
		for _, item := range report.Items {
			if item.Kind == kind && item.Cue == cue {
				return item
			}
		}
		t.Fatalf("no %s on cue %d", kind, cue)
		return Item{}
	}
	change, doubt, bare, name := item(KindChange, 1), item(KindDoubt, 2), item(KindDoubt, 4), item(KindName, 2)
	texts := textsOf(cues, map[int64]string{1: "這就是過度擬合。"})
	for label, tc := range map[string]struct {
		item  Item
		d     Decision
		want  map[int64]string
		pairs []Pair
		err   error
	}{
		"take a repair back":       {change, Decision{Action: ActionRevert}, map[int64]string{1: cues[0].Text}, []Pair{}, nil},
		"accept a proposal":        {doubt, Decision{Action: ActionAccept}, map[int64]string{2: "請國漢說明 scikit-learn。"}, []Pair{{"secure learn", "scikit-learn"}}, nil},
		"accept it everywhere":     {doubt, Decision{Action: ActionAccept, Everywhere: true}, map[int64]string{2: "請國漢說明 scikit-learn。", 3: "scikit-learn 由國漢負責。"}, []Pair{{"secure learn", "scikit-learn"}}, nil},
		"write something else":     {bare, Decision{Action: ActionEdit, Text: " 他說設成  0.1。"}, map[int64]string{4: "他說設成 0.1。"}, []Pair{{"點一", "0.1"}}, nil},
		"save without a change":    {bare, Decision{Action: ActionEdit, Text: cues[3].Text}, map[int64]string{}, []Pair{}, nil},
		"nothing was proposed":     {bare, Decision{Action: ActionAccept}, nil, nil, ErrUnsuitable},
		"empty text":               {bare, Decision{Action: ActionEdit, Text: " "}, nil, nil, ErrNoText},
		"confirm the words":        {doubt, Decision{Action: ActionKeep}, map[int64]string{}, nil, nil},
		"confirm a repair":         {change, Decision{Action: ActionKeep}, nil, nil, ErrUnsuitable},
		"unknown action":           {doubt, Decision{Action: "delete"}, nil, nil, ErrUnsuitable},
		"spell a name":             {name, Decision{Action: ActionEdit, Text: "柏翰"}, map[int64]string{2: "請柏翰說明 secure learn。", 3: "secure learn 由柏翰負責。"}, []Pair{{"國漢", "柏翰"}}, nil},
		"complete a name":          {name, Decision{Action: ActionEdit, Text: "陳國漢"}, map[int64]string{2: "請陳國漢說明 secure learn。", 3: "secure learn 由陳國漢負責。"}, []Pair{{"國漢", "陳國漢"}}, nil},
		"a name has no suggestion": {name, Decision{Action: ActionAccept}, nil, nil, ErrUnsuitable},
	} {
		got, pairs, err := report.Rewrite(tc.item, tc.d, texts)
		if err != tc.err || err == nil && (!reflect.DeepEqual(got, tc.want) || !reflect.DeepEqual(pairs, tc.pairs)) {
			t.Errorf("%s: %v %v (%v)\nwant %v %v (%v)", label, got, pairs, err, tc.want, tc.pairs, tc.err)
		}
	}

	// A name that was completed once is not completed again.
	if got := respell("陳國漢說，國漢會來。", "國漢", "陳國漢"); got != "陳國漢說，陳國漢會來。" {
		t.Errorf("respell = %q", got)
	}

	report.Record(name.ID, Decision{Action: ActionEdit, Text: "柏翰"})
	texts[2], texts[3] = "請柏翰說明 secure learn。", "secure learn 由柏翰負責。"
	if got := *report.Find(name.ID); report.Status(got, texts) != StatusKept || !reflect.DeepEqual(report.Names, []string{"柏翰"}) ||
		!reflect.DeepEqual(got.Places(texts), []int64{2, 3}) {
		t.Fatalf("after spelling the name: %+v, names %v", got, report.Names)
	}
	report.Record(name.ID, Decision{Action: ActionReopen})
	if got := *report.Find(name.ID); report.Status(got, texts) != StatusOpen || len(report.Names) != 0 {
		t.Fatalf("after reopening the name: %+v, names %v", got, report.Names)
	}
	report.Record(bare.ID, Decision{Action: ActionKeep})
	if status := report.Status(*report.Find(bare.ID), texts); status != StatusKept {
		t.Fatalf("a confirmed doubt is %q", status)
	}
	report.Record(change.ID, Decision{Action: ActionRevert}) // shows in the transcript itself
	if report.Find(change.ID).Kept {
		t.Fatal("a repair cannot be confirmed")
	}

	replaced := map[int64]string{901: "請國漢說明 secure learn。"}
	if report.Live(replaced) || report.Open(replaced) != 0 {
		t.Fatal("a new transcription makes the report obsolete")
	}
}

// Accepting a proposal must not change ordinary words where nobody questioned them.
func TestAcceptedProposalReachesOnlyTheSameMistake(t *testing.T) {
	texts := map[int64]string{1: "那就是這個方法。", 2: "就是這樣沒錯。", 3: "就是說還有別的。", 4: "這是達利畫的。", 5: "達利的架構。",
		6: "設成點一就好。", 7: "這兩個有點一樣。"}
	for _, c := range []struct {
		item   Item
		action string
		text   string
		want   []int64
	}{
		{Item{Kind: KindDoubt, Cue: 1, Before: texts[1], Quote: "就是", Suggestion: "那如果用這個方法。"}, ActionAccept, "", []int64{1}},
		{Item{Kind: KindDoubt, Cue: 1, Before: texts[1], Quote: "就是", Suggestion: "那如果用這個方法。", Also: []int64{3}}, ActionAccept, "", []int64{1, 3}},
		// A foreign word spelled by ear is wrong wherever it stands.
		{Item{Kind: KindDoubt, Cue: 4, Before: texts[4], Quote: "達利", Suggestion: "這是 DALL-E 畫的。"}, ActionAccept, "", []int64{4, 5}},
		{Item{Kind: KindDoubt, Cue: 6, Before: texts[6], Quote: "點一", Suggestion: "設成0.1就好。"}, ActionAccept, "", []int64{6}},
		// Whoever writes the words and asks for every place gets every place.
		{Item{Kind: KindDoubt, Cue: 1, Before: texts[1], Quote: "就是"}, ActionEdit, "那如果用這個方法。", []int64{1, 2, 3}},
	} {
		changed, _, err := (&Report{}).Rewrite(c.item, Decision{Action: c.action, Text: c.text, Everywhere: true}, texts)
		if got := slices.Sorted(maps.Keys(changed)); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s, also in %v: changed %v (%v), want %v", c.action, c.item.Quote, c.item.Also, changed, err, c.want)
		}
	}
}

// A correction made everywhere must not reach into other words.
func TestCorrectionsKeepToWholeWords(t *testing.T) {
	texts := map[int64]string{1: "It came form the model.", 2: "The information came form there.", 3: "We perform well.",
		4: "Mark is here.", 5: "Marketing is hard.", 6: "Ask Mark's team.", 7: "請Mark說明", 8: "這是渡女和。", 9: "過渡女和很常見。"}
	report := &Report{Cues: map[int64]string{}}
	for _, c := range []struct {
		item   Item
		d      Decision
		places []int64
		want   map[int64]string
	}{
		{Item{Kind: KindDoubt, Cue: 1, Before: texts[1], Quote: "form", Suggestion: "It came from the model.", Also: []int64{2, 3}}, Decision{Action: ActionAccept, Everywhere: true},
			[]int64{1}, map[int64]string{1: "It came from the model.", 2: "The information came from there."}},
		{Item{Kind: KindName, Cue: 4, Quote: "Mark"}, Decision{Action: ActionEdit, Text: "Marc"},
			[]int64{4, 6, 7}, map[int64]string{4: "Marc is here.", 6: "Ask Marc's team.", 7: "請Marc說明"}},
		{Item{Kind: KindDoubt, Cue: 8, Before: texts[8], Quote: "渡女和", Suggestion: "這是度擬合。", Also: []int64{9}}, Decision{Action: ActionAccept, Everywhere: true},
			[]int64{8}, map[int64]string{8: "這是度擬合。", 9: "過度擬合很常見。"}},
	} {
		changed, _, err := report.Rewrite(c.item, c.d, texts)
		if places := c.item.Places(texts); err != nil || !reflect.DeepEqual(changed, c.want) || !reflect.DeepEqual(places, c.places) {
			t.Errorf("%s: %v in %v (%v)", c.item.Quote, changed, places, err)
		}
	}
	// The words of a repair may be gone, and the same letters stand elsewhere.
	if got := carry("It came from there.", "It came form there.", "The from-scratch model came fromage."); got != "The form-scratch model came fromage." {
		t.Errorf("carried to %q", got)
	}
	if got := carry("It came form there.", "It came from there.", "The information came."); got != "" {
		t.Errorf("carried to %q", got)
	}
	for _, c := range [][4]string{
		{"MTDN and MTDNN", "MTDN", "MTDNN", "MTDNN and MTDNN"},
		{"MTDN and MTDNN", "MTDNN", "MTDN", "MTDN and MTDN"},
		{"陳國漢說，國漢會來。", "陳國漢", "國漢", "國漢說，國漢會來。"},
		{"雅婷婷說", "雅婷婷", "雅婷", "雅婷說"},
		{"先看規則，再看規則化", "規則", "規則化", "先看規則化，再看規則化"},
		{"過度擬合", "度擬", "過度", "過度擬合"},
		{"um the form um", "um", "", " the form "},
		{"unchanged", "", "x", "unchanged"},
	} {
		if got := respell(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%s with %s for %s: %s", c[0], c[2], c[1], got)
		}
	}
}

func TestOneAnswerSettlesAllSpellingsOfAName(t *testing.T) {
	cues := cuesOf(modelTalk...)
	for label, c := range map[string]struct {
		d    Decision
		want string
	}{
		"the usual one is right": {Decision{Action: ActionKeep}, "MTDNN"},
		"another one is":         {Decision{Action: ActionEdit, Text: "MTDN"}, "MTDN"},
		"none is":                {Decision{Action: ActionEdit, Text: "MT-DNN"}, "MT-DNN"},
	} {
		report := NewReport(cues, Options{Rounds: 7}, true, nil, &Result{Names: []Name{{Text: "MTDNN", Spellings: []string{"MTDN"}, Cues: []int64{1, 3, 5}}}})
		texts := textsOf(cues, nil)
		item := report.Items[0]
		if places := item.Places(texts); !reflect.DeepEqual(places, []int64{1, 3, 5}) || !strings.Contains(item.Reason, "「MTDN」") {
			t.Fatalf("places %v, reason %q", places, item.Reason)
		}
		changed, pairs, err := report.Rewrite(item, c.d, texts)
		if err != nil || len(pairs) == 0 {
			t.Fatalf("%s: pairs %v (%v)", label, pairs, err)
		}
		for id, text := range changed {
			texts[id] = text
		}
		report.Record(item.ID, c.d)
		if texts[1] != "We call it "+c.want+" here." || texts[3] != "The "+c.want+" is trained first." || texts[5] != "Then "+c.want+" is tuned." ||
			report.Status(report.Items[0], texts) != StatusKept || !reflect.DeepEqual(report.Names, []string{c.want}) {
			t.Errorf("%s: %v, names %v, status %q", label, texts, report.Names, report.Status(report.Items[0], texts))
		}
	}
}

// Taking an answer back has to bring the whole question back, not only the words.
func TestTakenBackAnswerAsksForTheSpellingAgain(t *testing.T) {
	texts := map[int64]string{1: "The REM model answers.", 2: "Realm’s reader takes a passage.", 3: "Then RE-M's writer starts.", 4: "We remove noise."}
	before := maps.Clone(texts)
	cues := []Cue{{ID: 1, Text: texts[1]}, {ID: 2, Text: texts[2]}, {ID: 3, Text: texts[3]}, {ID: 4, Text: texts[4]}}
	for _, answer := range []string{"REM", "Realm", "REALM"} {
		report := NewReport(cues, Options{Rounds: 7}, true, nil, &Result{Names: []Name{{Text: "REM", Spellings: []string{"Realm", "RE-M"}, Cues: []int64{1, 2, 3}}}})
		id, now := report.Items[0].ID, maps.Clone(before)
		if rivals, places := report.Items[0].Rivals(now), report.Items[0].Places(now); !reflect.DeepEqual(rivals, []string{"Realm", "RE-M"}) || !reflect.DeepEqual(places, []int64{1, 2, 3}) {
			t.Fatalf("rivals %v in %v", rivals, places)
		}
		decide := func(d Decision) {
			t.Helper()
			changed, _, err := report.Rewrite(report.Items[0], d, now)
			if err != nil {
				t.Fatal(err)
			}
			maps.Copy(now, changed)
			report.Record(id, d)
		}
		if answer == "REM" {
			decide(Decision{Action: ActionKeep})
		} else {
			decide(Decision{Action: ActionEdit, Text: answer})
		}
		if now[1] != "The "+answer+" model answers." || now[2] != answer+"’s reader takes a passage." || now[3] != "Then "+answer+"'s writer starts." || now[4] != before[4] || len(report.Items[0].Rivals(now)) != 0 || report.Open(now) != 0 {
			t.Fatalf("%s: %v, rivals %v, %d open", answer, now, report.Items[0].Rivals(now), report.Open(now))
		}
		// The website takes the spelling back, restores the lines and reopens.
		if answer != "REM" {
			decide(Decision{Action: ActionEdit, Text: "REM"})
		}
		maps.Copy(now, before)
		decide(Decision{Action: ActionReopen})
		item := report.Items[0]
		rivals := item.Rivals(now)
		slices.Sort(rivals)
		if item.Quote != "REM" || !reflect.DeepEqual(rivals, []string{"RE-M", "Realm"}) || report.Open(now) != 1 || len(report.Names) != 0 {
			t.Errorf("%s: asked again about %q or %v, %d open, names %v", answer, item.Quote, rivals, report.Open(now), report.Names)
		}
	}
}

func TestPartsMarkTheWording(t *testing.T) {
	for _, tc := range []struct {
		before, after string
		want          []Part
	}{
		{"這就是過渡擬合", "這就是過度擬合。", []Part{{Text: "這就是過"}, {Text: "度", Was: "渡", Changed: true}, {Text: "擬合。"}}},
		{"use the the index", "use the index", []Part{{Text: "use the "}, {Was: "the", Changed: true}, {Text: "index"}}},
		{"三層 L2", "三層的 L2 正則化", []Part{{Text: "三層"}, {Text: "的", Changed: true}, {Text: " L2 "}, {Text: "正則化", Changed: true}}},
		{"有沒有收到特速？", "有沒有收到？", []Part{{Text: "有沒有收到"}, {Was: "特速", Changed: true}, {Text: "？"}}},
		{"一樣", "一樣", []Part{{Text: "一樣"}}},
	} {
		if got := Parts(tc.before, tc.after); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Parts(%q, %q) = %+v", tc.before, tc.after, got)
		}
	}
}

// A single character often stands in a line more than once. Whoever rewrites the words in
// question has answered, and an edit next to them has not.
func TestAnEditAnswersTheQuestionAboutItsWords(t *testing.T) {
	before := "跟著我們的音樂，再跟著我的音頻。"
	report := &Report{Cues: map[int64]string{1: digestOf(before)}, Items: []Item{{ID: "a", Kind: KindDoubt, Cue: 1, Quote: "音", Before: before, Suggestion: "跟著我們的音樂，再跟著我的語頻。"}}}
	for text, want := range map[string]string{
		before: StatusOpen,
		"跟著我們的音樂，再跟著我的語頻。":  StatusEdited,
		"跟著我們的音樂，再跟著我的聲音。":  StatusEdited,
		"跟著我們的旋律，再跟著我的音頻。":  StatusOpen,
		"跟著音樂，再跟著我的音頻喔。":    StatusOpen,
		"跟著我們的音樂，再跟著我的新音頻。": StatusOpen,
		"跟著我們的音樂，再跟著我的音的頻。": StatusOpen,
	} {
		if got := report.Status(report.Items[0], map[int64]string{1: text}); got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
}
