package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/store"
)

// proofreadingFixture is a video whose last proofreading repaired one cue and
// left a doubt and a name to a person.
type proofreadingFixture struct {
	*translateJobFixture
	ids    []int64
	cookie *http.Cookie
}

type proofreadingView struct {
	Report *struct {
		Limit       int
		Stopped     string
		Rounds      []proofread.Round
		Independent bool
		UpdatedAt   string `json:"updated_at"`
	}
	Open       int
	Revision   int64
	Items      []proofreadingItem
	Changed    int
	Remembered int
	Segments   []map[string]any
}

func (v proofreadingView) item(kind string) proofreadingItem {
	at := slices.IndexFunc(v.Items, func(item proofreadingItem) bool { return item.Kind == kind })
	if at < 0 {
		return proofreadingItem{}
	}
	return v.Items[at]
}

func proofreadingFixtureOf(t *testing.T, texts ...string) *proofreadingFixture {
	t.Helper()
	f := &proofreadingFixture{translateJobFixture: newTranslateJobFixture(t, plainSegments(texts...))}
	f.cookie = signedIn(t, f.manager, f.owner)
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, segment := range segments {
		f.ids = append(f.ids, numberOf(segment["id"]))
	}
	return f
}

func newProofreadingFixture(t *testing.T) *proofreadingFixture {
	t.Helper()
	f := proofreadingFixtureOf(t, "今天要談過度擬合。", "這是林真宇老師教的。", "打開卓比特筆記本。", "林真宇說卓比特很好用。")
	cues := []proofread.Cue{}
	for i, text := range []string{"今天要談過渡擬合。", "這是林真宇老師教的。", "打開卓比特筆記本。", "林真宇說卓比特很好用。"} {
		cues = append(cues, proofread.Cue{ID: f.ids[i], Text: text})
	}
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, true, nil, &proofread.Result{
		Texts:   map[int64]string{f.ids[0]: "今天要談過度擬合。"},
		Changes: []proofread.Change{{Cue: f.ids[0], Round: 1, From: "過渡", To: "過度", Reason: "同音字", Heard: true}},
		Doubts: []proofread.Doubt{{Cue: f.ids[2], Round: 1, Quote: "卓比特", Before: "打開卓比特筆記本。",
			Suggestion: "打開 Jupyter 筆記本。", Reason: "像是軟體名稱", Heard: "打開朱彼特筆記本", Also: []int64{f.ids[3]}}},
		Names:   []proofread.Name{{Text: "林真宇", Cues: []int64{f.ids[1], f.ids[3]}}},
		Rounds:  []proofread.Round{{Number: 1, Fixed: 1, Doubts: 1, Sound: 75}, {Number: 2, Doubts: 1, Sound: 75}},
		Stopped: proofread.StoppedClean, StartedAt: 50,
	})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 2, report); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *proofreadingFixture) call(method, path string, body any, want int) (proofreadingView, *httptest.ResponseRecorder) {
	f.t.Helper()
	kind := ""
	if body != nil {
		kind = "application/json"
	}
	response := adminRequest(f.t, f.server, method, "/api/videos/"+f.videoID+"/proofreading"+path, f.cookie, kind, body)
	if response.Code != want {
		f.t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, want, response.Body)
	}
	view := proofreadingView{}
	if want == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
			f.t.Fatal(err)
		}
	}
	return view, response
}

func (f *proofreadingFixture) waiting() int64 {
	f.t.Helper()
	response := adminRequest(f.t, f.server, http.MethodGet, "/api/videos", f.cookie, "", nil)
	var list struct {
		Videos []struct {
			Open int64 `json:"proofreading_open"`
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Videos) != 1 {
		f.t.Fatalf("videos = %s (%v)", response.Body, err)
	}
	return list.Videos[0].Open
}

func TestProofreadingReportAPI(t *testing.T) {
	f := newProofreadingFixture(t)
	view, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	if view.Report == nil || view.Report.Limit != 7 || view.Report.Stopped != "clean" || len(view.Report.Rounds) != 2 || !view.Report.Independent || view.Report.UpdatedAt == "" {
		t.Fatalf("report = %+v", view.Report)
	}
	kinds := []string{}
	for _, item := range view.Items {
		kinds = append(kinds, item.Kind+":"+item.Status)
	}
	if want := []string{"name:open", "doubt:open", "change:applied"}; view.Open != 2 || !reflect.DeepEqual(kinds, want) {
		t.Fatalf("open %d, items %v, want %v", view.Open, kinds, want)
	}
	name, doubt, change := view.item(proofread.KindName), view.item(proofread.KindDoubt), view.item(proofread.KindChange)
	if !reflect.DeepEqual(name.SegmentIDs, []int64{f.ids[1], f.ids[3]}) || name.Quote != "林真宇" || name.Text != "這是林真宇老師教的。" || name.EndMS <= name.StartMS {
		t.Fatalf("name = %+v", name)
	}
	if doubt.Suggestion != "打開 Jupyter 筆記本。" || doubt.Elsewhere != 1 || doubt.Heard != "打開朱彼特筆記本" ||
		!slices.ContainsFunc(doubt.Parts, func(p proofread.Part) bool { return p.Changed && p.Was == "卓比特" && p.Text == "Jupyter" }) {
		t.Fatalf("doubt = %+v", doubt)
	}
	if change.Before != "今天要談過渡擬合。" || len(change.Edits) != 1 || !change.Edits[0].Heard ||
		!slices.ContainsFunc(change.Parts, func(p proofread.Part) bool { return p.Changed && p.Was == "渡" }) {
		t.Fatalf("change = %+v", change)
	}
	if f.waiting() != 2 {
		t.Fatalf("the library lists %d open places, want 2", f.waiting())
	}

	stranger := adminRequest(t, f.server, http.MethodGet, "/api/videos/"+f.videoID+"/proofreading", nil, "", nil)
	if stranger.Code != http.StatusUnauthorized {
		t.Fatalf("a visitor got %d", stranger.Code)
	}
}

// Two words that both belong in a video are chosen between place by place, and
// the report's order of questions reaches the reader.
func TestProofreadingQuestionsKeepTheirOrderAndPlace(t *testing.T) {
	texts := []string{"Ask the genie first.", "The genie is out.", "It took 15 days."}
	f := proofreadingFixtureOf(t, texts...)
	cues := []proofread.Cue{}
	for i, id := range f.ids {
		cues = append(cues, proofread.Cue{ID: id, Text: texts[i]})
	}
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, false, nil, &proofread.Result{Doubts: []proofread.Doubt{
		{Cue: f.ids[2], Quote: "15", Before: texts[2], Suggestion: "It took 50 days."},
		{Cue: f.ids[0], Quote: "genie", Before: texts[0], Suggestion: "Ask the GenAI first.", Apart: true},
	}, Minor: []proofread.Doubt{{Cue: f.ids[1], Quote: "out", Before: texts[1], Suggestion: "The genie is in."}}})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 2, report); err != nil {
		t.Fatal(err)
	}
	view, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	if len(view.Items) != 3 || view.Items[0].Quote != "15" || view.Items[1].Quote != "genie" || view.Items[1].Elsewhere != 0 {
		t.Fatalf("items = %+v", view.Items)
	}
	// A minor doubt waits for nobody, but whoever wants to look finds it.
	minor := view.Items[2]
	if view.Open != 2 || f.waiting() != 2 || minor.Status != proofread.StatusMinor || minor.Suggestion != "The genie is in." {
		t.Fatalf("%d open, minor %+v", view.Open, minor)
	}
	for _, step := range [][2]string{{"keep", proofread.StatusKept}, {"reopen", proofread.StatusMinor}} {
		if view, _ = f.call(http.MethodPost, "/"+minor.ID, map[string]any{"action": step[0]}, http.StatusOK); view.Items[2].Status != step[1] || view.Open != 2 {
			t.Fatalf("after %s: %+v, %d open", step[0], view.Items[2], view.Open)
		}
	}
	view, _ = f.call(http.MethodPost, "/"+view.Items[1].ID, map[string]any{"action": "accept", "everywhere": true}, http.StatusOK)
	if got := f.sources(); view.Changed != 1 || got[0] != "Ask the GenAI first." || got[1] != texts[1] {
		t.Fatalf("one answer changed %d cues: %v", view.Changed, got)
	}
}

// Accepting one proposal used to rewrite every line with the same everyday words, and
// both apps ask for that unless a person says no.
func TestAcceptedProposalLeavesEverydayWordsAlone(t *testing.T) {
	texts := []string{"那就是這個方法。", "就是這樣沒錯。", "就是說還有別的。"}
	f := proofreadingFixtureOf(t, texts...)
	cues := []proofread.Cue{}
	for i, id := range f.ids {
		cues = append(cues, proofread.Cue{ID: id, Text: texts[i]})
	}
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, true, nil, &proofread.Result{Doubts: []proofread.Doubt{
		{Cue: f.ids[0], Quote: "就是", Before: texts[0], Suggestion: "那如果用這個方法。"}}})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 2, report); err != nil {
		t.Fatal(err)
	}
	view, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	if view.Items[0].Elsewhere != 0 {
		t.Errorf("the answer is offered for %d other lines", view.Items[0].Elsewhere)
	}
	view, _ = f.call(http.MethodPost, "/"+view.Items[0].ID, map[string]any{"action": "accept", "everywhere": true}, http.StatusOK)
	if got, want := f.sources(), []string{"那如果用這個方法。", texts[1], texts[2]}; view.Changed != 1 || !reflect.DeepEqual(got, want) {
		t.Errorf("one answer changed %d lines: %v", view.Changed, got)
	}
}

func TestProofreadingReportIsAbsentUntilARunAndAfterANewTranscript(t *testing.T) {
	empty := proofreadingFixtureOf(t, "one")
	if view, _ := empty.call(http.MethodGet, "", nil, http.StatusOK); view.Report != nil || view.Open != 0 || len(view.Items) != 0 {
		t.Fatalf("view = %+v", view)
	}

	f := newProofreadingFixture(t)
	doubt, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	response := adminRequest(t, f.server, http.MethodPost, "/api/videos/"+f.videoID+"/transcript", f.cookie, "application/json",
		map[string]any{"segments": plainSegments("全新的字幕。")})
	if response.Code != http.StatusOK {
		t.Fatalf("replace subtitles = %d: %s", response.Code, response.Body)
	}
	if view, _ := f.call(http.MethodGet, "", nil, http.StatusOK); view.Report != nil || f.waiting() != 0 {
		t.Fatalf("a replaced transcript keeps %+v and %d open places", view.Report, f.waiting())
	}
	f.call(http.MethodPost, "/"+doubt.item(proofread.KindDoubt).ID, map[string]any{"action": "keep"}, http.StatusNotFound)
}

func TestProofreadingDecisions(t *testing.T) {
	f := newProofreadingFixture(t)
	view, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	doubt, name, change := "/"+view.item(proofread.KindDoubt).ID, "/"+view.item(proofread.KindName).ID, "/"+view.item(proofread.KindChange).ID

	// Accepting everywhere repairs both cues, teaches the dictionary, and
	// returns the subtitles as they are now.
	view, _ = f.call(http.MethodPost, doubt, map[string]any{"action": "accept", "everywhere": true, "remember": true, "base_revision": view.Revision}, http.StatusOK)
	if view.Changed != 2 || view.Remembered != 1 || view.Open != 1 || len(view.Segments) != 4 || view.item(proofread.KindDoubt).Status != proofread.StatusEdited {
		t.Fatalf("after accepting: %+v", view)
	}
	if got := f.sources(); got[2] != "打開 Jupyter 筆記本。" || got[3] != "林真宇說Jupyter很好用。" {
		t.Fatalf("transcript = %v", got)
	}
	advice, _, err := f.server.store.Dictionary(t.Context(), f.owner, store.DictionaryProofreading)
	if err != nil || len(advice) != 1 || advice[0].Source != "卓比特" || advice[0].Target != "Jupyter" {
		t.Fatalf("proofreading advice = %+v (%v)", advice, err)
	}
	if rules, _, err := f.server.store.Dictionary(t.Context(), f.owner, store.DictionaryTranscription); err != nil || len(rules) != 0 {
		t.Fatalf("contextual advice leaked into automatic replacements: %+v (%v)", rules, err)
	}

	// A name is spelled the same way wherever it comes up.
	view, _ = f.call(http.MethodPost, name, map[string]any{"action": "edit", "text": "林臻瑜"}, http.StatusOK)
	if got := f.sources(); view.Changed != 2 || view.Open != 0 || view.item(proofread.KindName).Status != proofread.StatusKept || got[1] != "這是林臻瑜老師教的。" || got[3] != "林臻瑜說Jupyter很好用。" {
		t.Fatalf("after the name: %+v, transcript %v", view, got)
	}
	if names := f.report().Names; !reflect.DeepEqual(names, []string{"林臻瑜"}) || f.waiting() != 0 {
		t.Fatalf("names = %v, %d open", names, f.waiting())
	}
	view, _ = f.call(http.MethodPost, name, map[string]any{"action": "reopen"}, http.StatusOK)
	if view.Changed != 0 || view.Open != 1 || view.Segments != nil {
		t.Fatalf("after reopening: %+v", view)
	}

	// A repair can be taken back and put in again.
	view, _ = f.call(http.MethodPost, change, map[string]any{"action": "revert"}, http.StatusOK)
	if view.item(proofread.KindChange).Status != proofread.StatusReverted || f.sources()[0] != "今天要談過渡擬合。" {
		t.Fatalf("after reverting: %+v", view.item(proofread.KindChange))
	}
	view, _ = f.call(http.MethodPost, change, map[string]any{"action": "accept"}, http.StatusOK)
	if view.item(proofread.KindChange).Status != proofread.StatusApplied || f.sources()[0] != "今天要談過度擬合。" {
		t.Fatalf("after accepting again: %+v", view.item(proofread.KindChange))
	}

	for _, tc := range []struct {
		path string
		body map[string]any
		want int
	}{
		{"/unknown", map[string]any{"action": "keep"}, http.StatusNotFound},
		{doubt, map[string]any{"action": "revert"}, http.StatusBadRequest},
		{doubt, map[string]any{"action": "edit", "text": "  "}, http.StatusBadRequest},
		{doubt, map[string]any{}, http.StatusBadRequest},
		{change, map[string]any{"action": "revert", "base_revision": "x"}, http.StatusBadRequest},
		{change, map[string]any{"action": "revert", "base_revision": 1}, http.StatusConflict},
	} {
		if _, response := f.call(http.MethodPost, tc.path, tc.body, tc.want); tc.want == http.StatusConflict {
			var conflict struct {
				Current int64 `json:"current_revision"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &conflict); err != nil || conflict.Current != view.Revision {
				t.Fatalf("conflict = %s, want revision %d", response.Body, view.Revision)
			}
		}
	}
	if f.sources()[0] != "今天要談過度擬合。" {
		t.Fatalf("a refused decision changed the transcript: %v", f.sources())
	}
}

// Phone and laptop show the same question. The laptop answers Realm, then the phone
// taps REM, which "keep" says because REM is the first choice on its screen.
func TestAnswerToAnOutdatedQuestionIsRefused(t *testing.T) {
	texts := []string{"The REM model answers.", "Realm takes a passage.", "REM again."}
	f := proofreadingFixtureOf(t, texts...)
	cues := []proofread.Cue{}
	for i, id := range f.ids {
		cues = append(cues, proofread.Cue{ID: id, Text: texts[i]})
	}
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, true, nil, &proofread.Result{
		Names: []proofread.Name{{Text: "REM", Spellings: []string{"Realm"}, Cues: f.ids}}})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 1, report); err != nil {
		t.Fatal(err)
	}
	seen, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	path := "/" + seen.item(proofread.KindName).ID
	f.call(http.MethodPost, path, map[string]any{"action": "edit", "text": "Realm", "base_revision": seen.Revision}, http.StatusOK)
	f.call(http.MethodPost, path, map[string]any{"action": "keep", "base_revision": seen.Revision}, http.StatusConflict)
	if names := f.report().Names; !reflect.DeepEqual(names, []string{"Realm"}) || f.sources()[0] != "The Realm model answers." {
		t.Errorf("names %v, transcript %v", names, f.sources())
	}
}

// A correction of a misheard word leaves the translation of the sentence, also when it
// covers several rows. A number, or another word altogether, does not.
func TestTranslationAfterADecision(t *testing.T) {
	texts := []string{"You ask the genie to write", "a test for the hole system.", "It took REM fifty days.", "And Realm reads the genie."}
	chinese := []string{"你請精靈替整個系統寫一個測試。", "", "REM 花了五十天。", "Realm 會讀精靈的話。"}
	for name, c := range map[string]struct {
		item     int
		decision map[string]any
		want     []string
	}{
		"a misheard word":     {0, map[string]any{"action": "accept"}, []string{chinese[0], chinese[2], chinese[3]}},
		"a number":            {1, map[string]any{"action": "accept"}, []string{chinese[0], chinese[3]}},
		"a name":              {2, map[string]any{"action": "edit", "text": "Realm"}, []string{chinese[0], "Realm 花了五十天。", chinese[3]}},
		"the usual name":      {2, map[string]any{"action": "keep"}, []string{chinese[0], chinese[2], "REM 會讀精靈的話。"}},
		"another word":        {3, map[string]any{"action": "edit", "text": "GenAI"}, []string{chinese[2]}},
		"the word as it is":   {3, map[string]any{"action": "keep"}, []string{chinese[0], chinese[2], chinese[3]}},
		"a sentence reworded": {0, map[string]any{"action": "edit", "text": "nothing at all for me."}, []string{chinese[2], chinese[3]}},
	} {
		f := proofreadingFixtureOf(t, texts...)
		at := func(ms int64) *int64 { return &ms }
		rows, translated := []map[string]any{}, []store.TranslationCueInput{}
		for i, text := range texts {
			rows = append(rows, map[string]any{"id": f.ids[i], "start_ms": int64(i) * 2000, "end_ms": int64(i)*2000 + 1900, "source_text": text, "translated_text": chinese[i]})
			if i != 1 {
				translated = append(translated, store.TranslationCueInput{StartMs: at(int64(i) * 2000), EndMs: at(int64(i)*2000 + 1900), Text: chinese[i], SourceSegmentIDs: []string{fmt.Sprint(f.ids[i])}})
			}
		}
		translated[0].EndMs, translated[0].SourceSegmentIDs = at(3900), []string{fmt.Sprint(f.ids[0]), fmt.Sprint(f.ids[1])}
		if _, err := f.server.store.ReplaceSegments(t.Context(), f.videoID, rows, &f.owner, translated); err != nil {
			t.Fatal(err)
		}
		segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
		if err != nil {
			t.Fatal(err)
		}
		cues := []proofread.Cue{}
		for i, segment := range segments {
			f.ids[i] = numberOf(segment["id"])
			cues = append(cues, proofread.Cue{ID: f.ids[i], Text: texts[i]})
		}
		report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, true, nil, &proofread.Result{
			Doubts: []proofread.Doubt{
				{Cue: f.ids[1], Quote: "hole", Before: texts[1], Suggestion: "a test for the whole system."},
				{Cue: f.ids[2], Quote: "fifty", Before: texts[2], Suggestion: "It took REM fifteen days."},
			},
			Names: []proofread.Name{{Text: "REM", Spellings: []string{"Realm"}, Cues: []int64{f.ids[2], f.ids[3]}},
				{Text: "genie", Spellings: []string{"GenAI"}, Cues: []int64{f.ids[0], f.ids[3]}, Guess: true}},
		})
		if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 2, report); err != nil {
			t.Fatal(err)
		}
		_, response := f.call(http.MethodGet, "", nil, http.StatusOK)
		if body := response.Body.String(); strings.Count(body, `"guess":true`) != 1 || !strings.Contains(body, `"spellings":["GenAI"]`) {
			t.Fatalf("the questions = %s", body)
		}
		item := report.Items[[]int{2, 3, 0, 1}[c.item]]
		c.decision["remember"] = true
		f.call(http.MethodPost, "/"+item.ID, c.decision, http.StatusOK)
		lexicon, err := f.server.store.GetCorrectionLexicon(t.Context(), f.owner)
		if err != nil {
			t.Fatal(err)
		}
		if entries, _ := lexicon["entries"].([]any); item.Guess && len(entries) > 0 {
			t.Errorf("%s: later videos get %v", name, entries)
		}
		list, err := f.server.store.ListTranslationCues(t.Context(), f.videoID, &f.owner)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, cue := range list {
			got = append(got, textValue(cue["text"]))
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s (%s): %q", name, item.Quote, got)
		}
	}
}

func TestProofreadingDecisionsWaitForRunningWork(t *testing.T) {
	f := newProofreadingFixture(t)
	view, _ := f.call(http.MethodGet, "", nil, http.StatusOK)
	if _, err := f.server.store.CreateJob(t.Context(), store.JobOptions{VideoID: f.videoID, Owner: &f.owner, Kind: "ai_correct"}); err != nil {
		t.Fatal(err)
	}
	f.call(http.MethodPost, "/"+view.item(proofread.KindDoubt).ID, map[string]any{"action": "keep"}, http.StatusConflict)
}

func TestEditingTheSubtitlesSettlesOpenPlaces(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(id int64) string
		body func(id int64) map[string]any
	}{
		{"in a batch", func(int64) string { return "/subtitles" }, func(id int64) map[string]any {
			return map[string]any{"operations": []any{map[string]any{"type": "set_text", "id": id, "source_text": "打開筆記本。"}}}
		}},
		{"one cue", func(id int64) string { return fmt.Sprintf("/transcript/%d", id) }, func(int64) map[string]any {
			return map[string]any{"source_text": "打開筆記本。"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProofreadingFixture(t)
			response := adminRequest(t, f.server, http.MethodPut, "/api/videos/"+f.videoID+tc.path(f.ids[2]), f.cookie, "application/json", tc.body(f.ids[2]))
			if response.Code != http.StatusOK {
				t.Fatalf("edit = %d: %s", response.Code, response.Body)
			}
			if view, _ := f.call(http.MethodGet, "", nil, http.StatusOK); view.Open != 1 || view.item(proofread.KindDoubt).Status != proofread.StatusEdited || f.waiting() != 1 {
				t.Fatalf("view = %+v, library %d", view, f.waiting())
			}
		})
	}
}

func TestLongNamesListAppliesInBatches(t *testing.T) {
	texts := slices.Repeat([]string{"林真宇來了。"}, 450)
	f := proofreadingFixtureOf(t, texts...)
	cues := []proofread.Cue{}
	for i, id := range f.ids {
		cues = append(cues, proofread.Cue{ID: id, Text: texts[i]})
	}
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, false, nil, &proofread.Result{Names: []proofread.Name{{Text: "林真宇", Cues: []int64{cues[0].ID}}}})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 1, report); err != nil {
		t.Fatal(err)
	}
	view, _ := f.call(http.MethodPost, "/"+report.Items[0].ID, map[string]any{"action": "edit", "text": "林臻瑜"}, http.StatusOK)
	if got := f.sources(); view.Changed != 450 || view.Open != 0 || got[0] != "林臻瑜來了。" || got[449] != "林臻瑜來了。" {
		t.Fatalf("changed %d, open %d", view.Changed, view.Open)
	}
}
