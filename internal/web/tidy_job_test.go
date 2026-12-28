package web

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/store"
)

// resume runs a job that got as far as its checkpoint says.
func (f *translateJobFixture) resume(kind string, checkpoint map[string]any, handler jobs.Handler) (map[string]any, []string) {
	f.t.Helper()
	ctx := context.Background()
	owner := f.owner
	job, err := f.server.store.CreateJob(ctx, store.JobOptions{VideoID: f.videoID, Owner: &owner, Kind: kind, Params: map[string]any{}, Checkpoint: checkpoint})
	if err != nil {
		f.t.Fatal(err)
	}
	f.pool.Register(kind, handler)
	id := textOf(job["id"])
	if _, err := f.pool.RunJob(ctx, id); err != nil {
		f.t.Fatal(err)
	}
	finished, err := f.server.store.GetJob(ctx, id, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	events, err := f.server.store.ListJobEvents(ctx, id, nil, 500)
	if err != nil {
		f.t.Fatal(err)
	}
	messages := []string{}
	for _, event := range events {
		messages = append(messages, textValue(event["message"]))
	}
	return finished, messages
}

// transcribed is the checkpoint of a job that has just transcribed the video.
func (f *translateJobFixture) transcribed() map[string]any {
	return map[string]any{"transcribe": true, tidyKey: false, tidyRevisionKey: f.revision()}
}

func (f *translateJobFixture) revision() int64 {
	f.t.Helper()
	revision, err := f.server.store.SubtitleRevision(f.t.Context(), f.videoID, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return revision
}

func (f *translateJobFixture) cues() []proofread.Cue {
	f.t.Helper()
	segments, err := f.server.store.ListSegments(f.t.Context(), f.videoID, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return correctionCues(segments)
}

func (f *translateJobFixture) saveReport(result *proofread.Result) {
	f.t.Helper()
	report := proofread.NewReport(f.cues(), proofread.Options{Rounds: 7}, true, nil, result)
	if err := f.server.store.SaveProofreading(f.t.Context(), f.videoID, len(result.Doubts)+len(result.Names), report); err != nil {
		f.t.Fatal(err)
	}
}

func (f *translateJobFixture) open() any {
	f.t.Helper()
	state, err := f.server.proofreadingState(f.t.Context(), f.videoID, f.owner)
	if err != nil {
		f.t.Fatal(err)
	}
	return state.payload()["open"]
}

func TestTidyMakesSubtitlesOfTheTranscript(t *testing.T) {
	rows := plainSegments("好，呃，我們目目前有十五分鐘。", "嗯。", "這樣可以嗎？", "嗯。", "請國漢說明 secure learn。")
	rows[2]["speaker"], rows[3]["speaker"] = "A", "B"
	rows[0]["word_timings"] = []any{
		map[string]any{"text": "好", "start_ms": 0, "end_ms": 100}, map[string]any{"text": "呃", "start_ms": 100, "end_ms": 200},
		map[string]any{"text": "我們", "start_ms": 200, "end_ms": 400}, map[string]any{"text": "目", "start_ms": 400, "end_ms": 500},
		map[string]any{"text": "目前", "start_ms": 500, "end_ms": 700}, map[string]any{"text": "有", "start_ms": 700, "end_ms": 800},
		map[string]any{"text": "十五分鐘", "start_ms": 800, "end_ms": 1000},
	}
	f := newTranslateJobFixture(t, rows)
	cues := f.cues()
	f.saveReport(&proofread.Result{
		Doubts: []proofread.Doubt{
			{Cue: cues[0].ID, Quote: "十五", Before: cues[0].Text, Suggestion: "好，呃，我們目目前有五十分鐘。"},
			{Cue: cues[4].ID, Quote: "secure learn", Before: cues[4].Text, Suggestion: "請國漢說明 scikit-learn。"},
		},
		Names: []proofread.Name{{Text: "國漢", Cues: []int64{cues[4].ID}}},
	})

	left := f.transcribed()
	job, messages := f.resume("transcribe", left, f.server.jobStepTidy)
	if textOf(job["status"]) != "completed" || !containsMessage(messages, "改寫 1 句，拿掉 1 句只有語助詞的字幕") {
		t.Fatalf("job %v: %s\n%q", job["status"], textOf(job["error"]), messages)
	}
	if got, want := f.sources(), []string{"好，我們目前有 15 分鐘。", "這樣可以嗎？", "嗯。", "請國漢說明 secure learn。"}; !slices.Equal(got, want) {
		t.Errorf("subtitles %q, want %q", got, want)
	}
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	words := []string{}
	timings, _ := segments[0]["word_timings"].([]any)
	for _, word := range mapsOf(timings) {
		words = append(words, textOf(word["text"]))
	}
	if !slices.Contains(words, "目前") || slices.Contains(words, "呃") {
		t.Errorf("the timed words are %q", words)
	}
	for i, segment := range segments {
		if numberOf(segment["ordinal"]) != int64(i) {
			t.Errorf("cue %d is number %v", i, segment["ordinal"])
		}
	}

	state, err := f.server.proofreadingState(t.Context(), f.videoID, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	payload := state.payload()
	if payload["open"] != 3 {
		t.Errorf("%v places wait for a person, want 3", payload["open"])
	}
	if decided := state.report.Decided(state.texts); len(decided) > 0 {
		t.Errorf("the next proofreading would skip %v as edited by a person", decided)
	}
	suggested := []string{}
	for _, item := range payload["items"].([]proofreadingItem) {
		suggested = append(suggested, item.Suggestion)
	}
	if !slices.Contains(suggested, "好，我們目前有 50 分鐘。") {
		t.Errorf("suggestions %q", suggested)
	}

	history, err := f.server.store.ListTranscriptVersions(t.Context(), f.videoID, nil)
	if err != nil || len(history) == 0 || textOf(history[0]["reason"]) != store.ArchiveTidy {
		t.Fatalf("history %v, %v", history, err)
	}
	// The container was replaced before the step was marked as done.
	revision := f.revision()
	job, messages = f.resume("transcribe", left, f.server.jobStepTidy)
	if len(messages) > 0 && (containsMessage(messages, "字幕整理") || containsMessage(messages, "有人改過字幕")) || f.revision() != revision {
		t.Errorf("tidying again: %q, revision %d", messages, f.revision())
	}
	if checkpoint, _ := job["checkpoint"].(map[string]any); numberOf(checkpoint["subtitle_revision"]) != revision {
		t.Errorf("the job goes on with revision %v, not %d", checkpoint["subtitle_revision"], revision)
	}
}

func TestTidyKeepsARecordingOfNothingButSounds(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("嗯。", "呃。"))
	if job, messages := f.resume("transcribe", f.transcribed(), f.server.jobStepTidy); textOf(job["status"]) != "completed" || containsMessage(messages, "字幕整理") {
		t.Fatalf("job %v: %q", job["status"], messages)
	}
	if left := f.sources(); len(left) != 2 {
		t.Errorf("%q are left", left)
	}
}

func TestTidyComesBetweenProofreadingAndTranslation(t *testing.T) {
	for _, kind := range []string{"pipeline", "transcribe"} {
		steps, _ := jobStepSequence(kind)
		if !strings.Contains(strings.Join(steps, " "), "ai_correct tidy translate") {
			t.Errorf("%s runs %v", kind, steps)
		}
	}
	// What was corrected by hand is not rewritten behind somebody's back.
	if steps, _ := jobStepSequence("ai_correct"); slices.Contains(steps, "tidy") {
		t.Errorf("a correction of its own runs %v", steps)
	}
}

// A job that an earlier release left behind goes on without this step: its translation
// belongs to the words as they are.
func TestTidyLeavesTheJobsOfAnEarlierRelease(t *testing.T) {
	rows := plainSegments("Um, so the the lens is here.", "It works, uh.", "The stage moves in Z.")
	for i, text := range []string{"所以鏡頭在這裡", "可以用", "載台沿 Z 軸移動"} {
		rows[i]["translated_text"] = text
	}
	f := newTranslateJobFixture(t, rows)
	_, chat := newTranslationStub(t)
	f.useChat(chat)
	sources, translations := f.sources(), f.translations()
	job, messages := f.resume("transcribe", map[string]any{
		"transcribe": true, "ai_correction_done": true, "translate": true, "unify_terms": true, "automatic_chapters": true,
	}, f.server.runVideoJob)
	if textOf(job["status"]) != "completed" {
		t.Fatalf("job %v: %s\n%q", job["status"], textOf(job["error"]), messages)
	}
	if !slices.Equal(f.sources(), sources) || !maps.Equal(f.translations(), translations) {
		t.Errorf("the job left %q and %q", f.sources(), f.translations())
	}
}

func TestTidyLeavesWhatAPersonWrote(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("呃，請按按扭。", "我我們開始。"))
	checkpoint, owner := f.transcribed(), f.owner
	if _, err := f.server.store.UpdateSegment(t.Context(), f.videoID, f.cues()[0].ID, map[string]any{"source_text": "呃，請按這個按鈕。"}, &owner); err != nil {
		t.Fatal(err)
	}
	want := f.sources()
	_, messages := f.resume("transcribe", checkpoint, f.server.jobStepTidy)
	if !slices.Equal(f.sources(), want) || !containsMessage(messages, "有人改過字幕") {
		t.Errorf("the transcript became %q; log %q", f.sources(), messages)
	}
}

// The proofreading in between is no edit of a person, but one before or after it is.
func TestTidyFollowsTheProofreadingOfItsJob(t *testing.T) {
	for _, edited := range []bool{false, true} {
		f := newTranslateJobFixture(t, plainSegments("呃，"+lectureCues[0], lectureCues[1], lectureCues[2]))
		model := &listener{said: map[string]string{"呃，" + lectureCues[0]: "呃，今天要談過度擬合。"}}
		f.useChat(model.serve(t))
		checkpoint, owner := f.transcribed(), f.owner
		if edited {
			if _, err := f.server.store.UpdateSegment(t.Context(), f.videoID, f.cues()[2].ID, map[string]any{"source_text": "嗯，模型把雜訊背了。"}, &owner); err != nil {
				t.Fatal(err)
			}
		}
		job, messages := f.resume("transcribe", checkpoint, func(ctx context.Context, job *jobs.Context) error {
			if err := f.server.jobStepAICorrect(ctx, job); err != nil {
				return err
			}
			return f.server.jobStepTidy(ctx, job)
		})
		if textOf(job["status"]) != "completed" {
			t.Fatalf("job %v: %v", job["status"], job["error"])
		}
		want := "今天要談過度擬合。"
		if edited {
			want = "呃，" + want
		}
		if got := f.sources()[0]; got != want || containsMessage(messages, "有人改過字幕") != edited {
			t.Errorf("edited %v: %q; log %q", edited, got, messages)
		}
	}
}

// The history tells who wrote a revision. What the job remembers may be older: it can fail
// between writing the corrected transcript and noting that it did.
func TestTidyKnowsWhoWroteTheLastRevision(t *testing.T) {
	for _, edited := range []bool{false, true} {
		f := newTranslateJobFixture(t, plainSegments("呃，我們目目前在這裡。", "嗯，下一張。"))
		checkpoint, cue, owner := f.transcribed(), f.cues()[0].ID, f.owner
		_, messages := f.resume("transcribe", checkpoint, func(ctx context.Context, job *jobs.Context) error {
			if _, err := f.server.store.ApplyAITranscriptCorrection(ctx, f.videoID, []any{[]any{cue, "呃，我們目目前在那裡。"}}, nil, nil,
				store.ArchiveProofread, jobSubtitleLease(job)); err != nil {
				return err
			}
			if edited {
				if _, err := f.server.store.UpdateSegment(ctx, f.videoID, cue, map[string]any{"source_text": "呃，我們目目前在哪裡？"}, &owner); err != nil {
					return err
				}
			}
			return f.server.jobStepTidy(ctx, job)
		})
		want := []string{"我們目前在那裡。", "下一張。"}
		if edited {
			want = []string{"呃，我們目目前在哪裡？", "嗯，下一張。"}
		}
		if got := f.sources(); !slices.Equal(got, want) || containsMessage(messages, "有人改過字幕") != edited {
			t.Errorf("edited %v: %q; log %q", edited, got, messages)
		}
	}
}

// Characters outside of ASCII behind a sound once broke the text, and PostgreSQL refused it.
func TestTidyWritesWholeCharacters(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("Um — I think so.", "Uh, “yes” is what they said.", "And we have to move it."))
	if job, _ := f.resume("transcribe", f.transcribed(), f.server.jobStepTidy); textOf(job["status"]) != "completed" {
		t.Fatalf("job %v: %v", job["status"], job["error"])
	}
	if got, want := f.sources(), []string{"— I think so.", "“Yes” is what they said.", "And we have to move it."}; !slices.Equal(got, want) {
		t.Errorf("subtitles %q, want %q", got, want)
	}
}

func TestTidyAndItsReportAreOneChange(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("呃，我們開始。"))
	f.saveReport(&proofread.Result{})
	cue, broken := f.cues()[0], errors.New("the report cannot be written")
	sources, revision := f.sources(), f.revision()
	f.resume("transcribe", f.transcribed(), func(ctx context.Context, job *jobs.Context) error {
		_, err := f.server.store.TidyTranscript(ctx, f.videoID, map[int64]string{cue.ID: "我們開始。"}, nil, nil,
			func([]byte) (any, int, error) { return nil, 0, broken }, jobSubtitleLease(job))
		if !errors.Is(err, broken) {
			t.Errorf("the failure was lost: %v", err)
		}
		return nil
	})
	if !slices.Equal(f.sources(), sources) || f.revision() != revision {
		t.Errorf("a half of the change was written: %q, revision %d", f.sources(), f.revision())
	}
}

func TestTidyKeepsTheNamesInQuestion(t *testing.T) {
	for line, name := range map[string]string{"呃，請十一說明。": "十一", "呃，這是陳二五的作品。": "陳二五", "呃，請AI小編說明。": "AI小編"} {
		f := newTranslateJobFixture(t, plainSegments(line, "我們開始。"))
		f.saveReport(&proofread.Result{Names: []proofread.Name{{Text: name, Cues: []int64{f.cues()[0].ID}}}})
		f.resume("transcribe", f.transcribed(), f.server.jobStepTidy)
		if open := f.open(); open != 1 {
			t.Errorf("%s: %v questions are left; the cue is %q", name, open, f.sources()[0])
		}
	}
}

// Each of these words has a number in it that would become figures.
func TestTidyKeepsTheWordsSomebodySettled(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("呃，三十六間茶屋開門了。", "呃，這是十二年國教。", "呃，約在十八號酒館。", "呃，先來個四十分鐘小睡。", "呃，一共十五分鐘。"))
	report := proofread.NewReport(f.cues(), proofread.Options{Rounds: 7}, true, []string{"三十六間茶屋"}, &proofread.Result{})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 0, report); err != nil {
		t.Fatal(err)
	}
	owner := f.owner
	f.pool.Register("transcribe", f.server.jobStepTidy)
	job, err := f.server.store.CreateJob(t.Context(), store.JobOptions{VideoID: f.videoID, Owner: &owner, Kind: "transcribe", Checkpoint: f.transcribed(),
		Glossary: []any{map[string]any{"source": "power nap", "target": "四十分鐘小睡"}},
		Params: map[string]any{"corrections": map[string]any{
			"rules":  []any{map[string]any{"source": "十二年國叫", "target": "十二年國教"}},
			"advice": []any{map[string]any{"source": "十八號九館", "target": "十八號酒館"}},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.RunJob(t.Context(), textOf(job["id"])); err != nil {
		t.Fatal(err)
	}
	want := []string{"呃，三十六間茶屋開門了。", "呃，這是十二年國教。", "呃，約在十八號酒館。", "呃，先來個四十分鐘小睡。", "一共 15 分鐘。"}
	if got := f.sources(); !slices.Equal(got, want) {
		t.Errorf("subtitles %q, want %q", got, want)
	}
}

func TestTidyKeepsASoundInQuestion(t *testing.T) {
	for _, asked := range []bool{false, true} {
		f := newTranslateJobFixture(t, plainSegments("我們走到這裡。", "嗯。", "呃，那我們走。"))
		want, open := []string{"我們走到這裡。", "那我們走。"}, 0
		if asked {
			want, open = []string{"我們走到這裡。", "嗯。", "那我們走。"}, 1
			f.saveReport(&proofread.Result{Doubts: []proofread.Doubt{{Cue: f.cues()[1].ID, Quote: "嗯", Before: "嗯。", Suggestion: "不。"}}})
		}
		f.resume("transcribe", f.transcribed(), f.server.jobStepTidy)
		if got := f.sources(); !slices.Equal(got, want) || asked && f.open() != open {
			t.Errorf("asked %v: subtitles %q with %v questions", asked, got, f.open())
		}
		if asked {
			if item := f.report().Items[0]; item.Quote != "嗯" || item.Suggested("嗯。") != "不。" {
				t.Errorf("the question became %+v", item)
			}
		}
	}
}

// A line is left alone for the sake of a name. Taking its repair back brings the old words back.
func TestTidyLeavesTheReportOfALineItLeaves(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("呃，三十五間茶屋開門了。", "呃，好的。"))
	cues := f.cues()
	repaired := "呃，三十六間茶屋開門了。"
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, true, []string{"三十六間茶屋"}, &proofread.Result{
		Texts:   map[int64]string{cues[0].ID: repaired},
		Changes: []proofread.Change{{Cue: cues[0].ID, Round: 1, From: "三十五", To: "三十六"}},
	})
	f.resume("transcribe", f.transcribed(), func(ctx context.Context, job *jobs.Context) error {
		if _, err := f.server.store.ApplyAITranscriptCorrection(ctx, f.videoID, []any{[]any{cues[0].ID, repaired}}, nil, nil,
			store.ArchiveProofread, jobSubtitleLease(job)); err != nil {
			return err
		}
		if err := f.server.store.SaveProofreading(ctx, f.videoID, 0, report); err != nil {
			return err
		}
		return f.server.jobStepTidy(ctx, job)
	})
	if got := f.sources(); !slices.Equal(got, []string{repaired, "好的。"}) {
		t.Fatalf("subtitles %q", got)
	}
	left := f.report()
	changed, _, err := left.Rewrite(left.Items[0], proofread.Decision{Action: proofread.ActionRevert}, map[int64]string{cues[0].ID: repaired})
	if err != nil || changed[cues[0].ID] != cues[0].Text {
		t.Errorf("taking the repair back gives %v, %v", changed, err)
	}
}

// A repair that the rules would have made as well is no news, and nobody took it back.
func TestTidyDropsRepairsThatNoLongerShow(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("我們目目前在這裡。", "呃，好的。"))
	before := f.cues()
	report := proofread.NewReport(before, proofread.Options{Rounds: 7}, true, nil, &proofread.Result{
		Texts:   map[int64]string{before[0].ID: "我們目前在這裡。"},
		Changes: []proofread.Change{{Cue: before[0].ID, Round: 1, From: "目目前", To: "目前"}},
	})
	checkpoint := f.transcribed()
	f.resume("transcribe", checkpoint, func(ctx context.Context, job *jobs.Context) error {
		if _, err := f.server.store.ApplyAITranscriptCorrection(ctx, f.videoID, []any{[]any{before[0].ID, "我們目前在這裡。"}}, nil, nil,
			store.ArchiveProofread, jobSubtitleLease(job)); err != nil {
			return err
		}
		if err := f.server.store.SaveProofreading(ctx, f.videoID, 0, report); err != nil {
			return err
		}
		return f.server.jobStepTidy(ctx, job)
	})
	state, err := f.server.proofreadingState(t.Context(), f.videoID, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.sources(); !slices.Equal(got, []string{"我們目前在這裡。", "好的。"}) || len(state.report.Items) != 0 {
		t.Errorf("subtitles %q; items %+v", got, state.report.Items)
	}
}

func TestTidyRemembersTheRevisionItMayChange(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("呃，我們開始。"))
	job, _ := f.resume("transcribe", f.transcribed(), f.server.jobStepTidy)
	checkpoint, _ := job["checkpoint"].(map[string]any)
	if checkpoint[tidyKey] != true || numberOf(checkpoint["subtitle_revision"]) != f.revision() {
		t.Errorf("checkpoint %v at revision %d", checkpoint, f.revision())
	}
	if got := f.sources(); !reflect.DeepEqual(got, []string{"我們開始。"}) {
		t.Errorf("subtitles %q", got)
	}
}
