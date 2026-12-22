// Package proofread improves a speech-to-text transcript in verified rounds.
//
// Asking a model to rewrite a transcript again and again does not converge: it
// repairs some words and damages others, because every pass sees the same text
// and trusts its own guess. A round here has separate steps instead:
//
//  1. read:   a model goes through the whole transcript and lists the places it
//     believes were misheard;
//  2. judge:  each wording change is compared blind, without saying which side
//     is the transcript and which is the proposal; a tie keeps the transcript;
//  3. settle: sound, numbers, negation and the second hearing decide whether
//     the judged change may be written;
//  4. listen: places that stay doubtful are cut from the recording and
//     transcribed again;
//  5. study:  what was heard is weighed at once, through steps 1 to 3 again for
//     those places only.
//
// The run ends with the first round that repairs nothing, and never exceeds the
// round limit, so every round but the last has improved the transcript. What
// could not be settled is reported as a doubt for a person to check instead of
// being guessed.
package proofread

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/es94111/vidora/internal/ai"
)

// MaxRounds is the most rounds one run may take.
const MaxRounds = ai.MaxCorrectionPasses

// Reasons a run ended.
const (
	StoppedClean = "clean" // a whole round found nothing left to improve
	StoppedLimit = "limit" // the last allowed round still improved something
)

// Cue is one subtitle segment.
type Cue struct {
	ID      int64
	StartMS int64
	EndMS   int64
	Text    string
}

// Options describe the transcript and what is already known about it.
type Options struct {
	// Rounds is the upper limit, 1 to MaxRounds.
	Rounds   int
	Language string
	Theme    string
	// Dictionary holds the owner's corrections; they always apply.
	Dictionary []ai.GlossaryTerm
	// Terms are spellings offered as reference.
	Terms []ai.GlossaryTerm
	// Decided cues were settled by a person. They are read for context and
	// never rewritten.
	Decided map[int64]bool
}

// Clip is a stretch of the recording to transcribe again.
type Clip struct {
	StartMS int64
	EndMS   int64
}

// Tools are the services a run needs. Only Complete is required.
type Tools struct {
	Complete ai.CompleteFunc
	// Listen transcribes a clip without being told what the transcript says.
	// Nil means the recording is not available.
	Listen func(Clip) (string, error)
	// Independent reports that Listen uses a different recogniser from the one
	// that produced the transcript, so agreement between them is evidence.
	Independent bool
	// ListenMS caps the audio sent for a second hearing.
	ListenMS int64
	// Workers is how many requests may run at once; 0 means one.
	Workers int
	// Check returns an error once the run should stop.
	Check func() error
	// Save persists the state after every paid call.
	Save func(*State) error
	// Progress is told about every step; Note receives log lines.
	Progress func(Progress)
	Note     func(string)
}

// Progress describes the step in flight for people watching the job.
type Progress struct {
	Round  int
	Limit  int
	Step   string // brief, read, judge, listen or study
	Done   int
	Total  int
	Fixed  int
	Doubts int
}

// Change is one wording repair that was written to the transcript.
type Change struct {
	Cue    int64  `json:"cue"`
	Round  int    `json:"round"`
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
	// Heard reports that the second hearing supported the change.
	Heard bool `json:"heard"`
}

// Doubt is a place the run could not settle on its own.
type Doubt struct {
	Cue        int64  `json:"cue"`
	Round      int    `json:"round"`
	Quote      string `json:"quote"`
	Before     string `json:"before"`     // the cue when the doubt came up
	Suggestion string `json:"suggestion"` // the cue as proposed, empty without a proposal
	Reason     string `json:"reason"`
	Heard      string `json:"heard"`
	// Minor doubts have been raised once and only ask for another look. They are
	// not reported.
	Minor bool `json:"minor,omitempty"`
}

// Name is a person's name in the transcript. Its sound was heard, but nothing
// says how it is written, so a person confirms it once.
type Name struct {
	Text string  `json:"text"`
	Cues []int64 `json:"cues"`
}

// Round summarises one completed round.
type Round struct {
	Number   int `json:"round"`
	Fixed    int `json:"fixed"`  // wording repairs
	Tidied   int `json:"tidied"` // cues with punctuation or script changes only
	Refused  int `json:"refused"`
	Listened int `json:"listened"` // clips heard again
	Studied  int `json:"studied"`  // cues weighed once more after listening
	Doubts   int `json:"doubts"`   // still open after the round
	// Sound is the share of cues, in percent, in which later rounds found
	// nothing to repair and no doubt remains.
	Sound float64 `json:"sound"`
}

// Result is the outcome of a finished run.
type Result struct {
	Texts     map[int64]string // cues whose text changed
	Rounds    []Round
	Changes   []Change
	Doubts    []Doubt
	Names     []Name
	Stopped   string
	StartedAt float64 // share of sound cues before round one
	HeardMS   int64
	Clips     int
}

func digestOf(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:8])
}

// Digest fingerprints the transcript a state belongs to.
func Digest(cues []Cue, options Options) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "v1\x1f%d\x1f", options.Rounds)
	for _, cue := range cues {
		fmt.Fprintf(hash, "%d\x1f%d\x1f%s\x1e", cue.ID, cue.StartMS, cue.Text)
	}
	return hex.EncodeToString(hash.Sum(nil))[:32]
}

// phases of a round, in order.
const (
	phaseBrief  = "brief"
	phaseRead   = "read"
	phaseJudge  = "judge"
	phaseListen = "listen"
	phaseDone   = "done"
)

// State is everything needed to resume after a restart. It is saved after each
// call to a paid service.
type State struct {
	Digest     string           `json:"digest"`
	Round      int              `json:"round"`
	Phase      string           `json:"phase"`
	Cursor     int              `json:"cursor"`
	Topic      string           `json:"topic"`
	Terms      []term           `json:"terms"`
	People     []string         `json:"people"`
	Texts      map[int64]string `json:"texts"`
	Studying   bool             `json:"studying"` // the second half of a round
	Hearings   int              `json:"hearings"` // times this round went listening
	Open       []int64          `json:"open"`     // cues the reading in progress covers
	Ideas      []idea           `json:"ideas"`
	Flags      []flag           `json:"flags"`
	Clips      []Clip           `json:"clips"`
	Heard      map[int64]string `json:"heard"`    // second hearing of a cue
	Listened   map[int64]int    `json:"listened"` // how often a clip covered the cue
	Misses     int              `json:"misses"`   // clips that failed in a row
	HeardMS    int64            `json:"heard_ms"`
	ClipsHeard int              `json:"clips_heard"`
	Refused    map[string]bool  `json:"refused"`
	Tried      map[int64]string `json:"tried"`  // evidence a cue was last studied with
	Raised     map[int64]int    `json:"raised"` // round a minor concern first came up
	Tidied     map[int64]int    `json:"tidied"`
	Current    Round            `json:"current"`
	Rounds     []Round          `json:"rounds"`
	Changes    []Change         `json:"changes"`
	Doubts     []Doubt          `json:"doubts"`
	Stopped    string           `json:"stopped"`
}

// term is a spelling the overview established, with the ways it was misheard.
type term struct {
	Term  string   `json:"term"`
	Heard []string `json:"heard,omitempty"`
}

// idea is a proposed new text for one cue. Verdicts follow its wording hunks.
type idea struct {
	Cue      int64    `json:"cue"`
	Source   string   `json:"source,omitempty"`
	Before   string   `json:"before"`
	After    string   `json:"after"`
	Why      string   `json:"why"`
	Verdicts []string `json:"verdicts,omitempty"`
}

// Where an idea came from, when it was not the reader.
const (
	fromEcho    = "echo"  // an accepted repair, tried on the same words elsewhere
	fromHearing = "heard" // what the second hearing wrote instead
)

// flag is a cue the reader found wrong without knowing the right words.
type flag struct {
	Cue   int64  `json:"cue"`
	Quote string `json:"quote"`
	Why   string `json:"why"`
}

type run struct {
	cues    []Cue
	at      map[int64]int
	options Options
	tools   Tools
	state   *State
	chinese bool
	mark    int // changes made before the settling in progress
	noting  sync.Mutex
}

// Run proofreads the cues. A state from an interrupted run of the same
// transcript continues where it stopped; any other state starts over.
func Run(cues []Cue, options Options, tools Tools, saved *State) (*Result, error) {
	if tools.Complete == nil {
		return nil, errors.New("proofread: Complete is required")
	}
	options.Rounds = min(max(options.Rounds, 1), MaxRounds)
	r := &run{options: options, tools: tools, at: map[int64]int{}}
	for _, cue := range cues {
		if strings.TrimSpace(cue.Text) == "" {
			continue
		}
		r.at[cue.ID] = len(r.cues)
		r.cues = append(r.cues, cue)
	}
	r.chinese = r.isChinese()
	digest := Digest(cues, options)
	r.state = saved
	if saved == nil || saved.Digest != digest {
		r.state = &State{Digest: digest}
		r.startRound(1)
	}
	r.prepare()
	if len(r.cues) == 0 {
		r.state.Phase, r.state.Stopped = phaseDone, StoppedClean
	}
	for r.state.Phase != phaseDone {
		if err := r.check(); err != nil {
			return nil, err
		}
		var err error
		switch r.state.Phase {
		case phaseBrief:
			err = r.brief()
		case phaseRead:
			err = r.read()
		case phaseJudge:
			err = r.judge()
		case phaseListen:
			err = r.listen()
		default:
			return nil, fmt.Errorf("proofread: unknown phase %q", r.state.Phase)
		}
		if err != nil {
			return nil, err
		}
		if err := r.save(); err != nil {
			return nil, err
		}
	}
	return r.result(), nil
}

// prepare fills what a new or decoded state lacks. A Chinese transcript is
// written in Traditional characters and full-width marks from the start: that
// needs no judgement, and the readings can then concentrate on what was misheard.
func (r *run) prepare() {
	s := r.state
	if s.Heard == nil {
		s.Heard = map[int64]string{}
	}
	if s.Listened == nil {
		s.Listened = map[int64]int{}
	}
	if s.Refused == nil {
		s.Refused = map[string]bool{}
	}
	if s.Tried == nil {
		s.Tried = map[int64]string{}
	}
	if s.Raised == nil {
		s.Raised = map[int64]int{}
	}
	if s.Tidied == nil {
		s.Tidied = map[int64]int{}
	}
	if s.Texts != nil {
		return
	}
	s.Texts = map[int64]string{}
	for i, cue := range r.cues {
		if text := r.original(i); text != cue.Text && !r.options.Decided[cue.ID] {
			s.Texts[cue.ID] = text
		}
	}
}

// original is what the recogniser wrote for the cue at index i, in the script the
// run works with.
func (r *run) original(i int) string { return r.typeset(r.cues[i].Text) }

// typeset gives any text that enters a Chinese transcript the same characters
// and marks, whoever wrote it: the recogniser, the reader or the second hearing.
func (r *run) typeset(text string) string {
	if r.chinese {
		return Punctuate(Traditional(text))
	}
	return text
}

func (r *run) check() error {
	if r.tools.Check == nil {
		return nil
	}
	return r.tools.Check()
}

func (r *run) save() error {
	if r.tools.Save == nil {
		return nil
	}
	return r.tools.Save(r.state)
}

func (r *run) note(format string, args ...any) {
	if r.tools.Note != nil {
		r.noting.Lock()
		defer r.noting.Unlock()
		r.tools.Note(fmt.Sprintf(format, args...))
	}
}

// batch handles the next few of total items at once, starting at the cursor.
// Work must not touch the state; what it returns is stored by the caller in
// order, so the outcome does not depend on which request finished first.
func batch[T any](r *run, step string, total int, work func(i int) (T, error)) ([]T, error) {
	s := r.state
	r.progress(step, s.Cursor, total)
	size := min(max(r.tools.Workers, 1), total-s.Cursor)
	results, failures := make([]T, size), make([]error, size)
	var group sync.WaitGroup
	for i := range size {
		group.Go(func() { results[i], failures[i] = work(s.Cursor + i) })
	}
	group.Wait()
	for _, err := range failures {
		if err != nil {
			return nil, err
		}
	}
	s.Cursor += size
	return results, nil
}

func (r *run) progress(step string, done, total int) {
	if r.tools.Progress != nil {
		r.tools.Progress(Progress{Round: r.state.Round, Limit: r.options.Rounds, Step: step,
			Done: done, Total: total, Fixed: len(r.state.Changes), Doubts: len(r.doubts())})
	}
}

func (r *run) allIDs() []int64 {
	ids := make([]int64, 0, len(r.cues))
	for _, cue := range r.cues {
		ids = append(ids, cue.ID)
	}
	return ids
}

// text is the current wording of the cue at index i, or "" outside the list.
func (r *run) text(i int) string {
	if i < 0 || i >= len(r.cues) {
		return ""
	}
	if text, ok := r.state.Texts[r.cues[i].ID]; ok {
		return text
	}
	return r.cues[i].Text
}

func (r *run) isChinese() bool {
	if ai.IsChineseLanguage(r.options.Language) {
		return true
	}
	chinese, letters := 0, 0
	for _, cue := range r.cues[:min(len(r.cues), 200)] {
		for _, item := range tokenize(cue.Text) {
			switch item.kind {
			case han:
				chinese++
			case word:
				letters++
			}
		}
	}
	return chinese > letters
}

// startRound begins a pass over the whole transcript.
func (r *run) startRound(number int) {
	s := r.state
	s.Round, s.Current, s.Cursor = number, Round{Number: number}, 0
	s.Open, s.Studying, s.Hearings = r.allIDs(), false, 0
	s.Phase = phaseRead
	if number <= 2 {
		// The spellings collected from the raw transcript may be wrong
		// themselves; the second round collects them again with what is known by
		// then.
		s.Phase, s.Terms, s.People = phaseBrief, nil, nil
	}
}

// advance moves on after proposals were settled or clips were heard: listen to
// what is in doubt, weigh what was heard, close the round.
func (r *run) advance() {
	s := r.state
	s.Cursor, s.Ideas, s.Flags, s.Clips = 0, nil, nil, nil
	if !s.Studying {
		if s.Clips = r.planClips(); len(s.Clips) > 0 {
			s.Phase = phaseListen
			s.Hearings++
			return
		}
		if s.Open = r.unexamined(); len(s.Open) > 0 {
			s.Phase, s.Studying = phaseRead, true
			s.Current.Studied = len(s.Open)
			return
		}
	}
	r.finishRound()
}

// finishRound closes the round. A round that repaired nothing is the last one:
// another would see the same text with the same evidence. One reading can miss
// what a second look finds, though, so the first round never ends the run
// unless it is the only one.
func (r *run) finishRound() {
	s := r.state
	s.Current.Doubts = len(r.doubts())
	s.Rounds = append(s.Rounds, s.Current)
	r.note("第 %d／%d 輪完成：修正 %d 處用字，另調整 %d 段標點，重聽 %d 段錄音，還有 %d 處存疑。",
		s.Round, r.options.Rounds, s.Current.Fixed, s.Current.Tidied, s.Current.Listened, s.Current.Doubts)
	switch {
	case s.Current.Fixed == 0 && (s.Round > 1 || r.options.Rounds == 1):
		s.Phase, s.Stopped = phaseDone, StoppedClean
	case s.Round >= r.options.Rounds:
		s.Phase, s.Stopped = phaseDone, StoppedLimit
	default:
		r.startRound(s.Round + 1)
	}
}

// unexamined lists the cues with something left to weigh: open doubts, and
// places where the second hearing disagrees with the transcript.
func (r *run) unexamined() []int64 {
	doubted := map[int64]bool{}
	for _, doubt := range r.state.Doubts {
		doubted[doubt.Cue] = true
	}
	open := []int64{}
	for i, cue := range r.cues {
		if (doubted[cue.ID] || r.heard(i) != "") && r.state.Tried[cue.ID] != r.evidence(i) && !r.options.Decided[cue.ID] {
			open = append(open, cue.ID)
		}
	}
	return open
}

// evidence identifies everything known about a cue. Studying it again with the
// same evidence would only repeat the same answer.
func (r *run) evidence(at int) string {
	return digestOf(r.text(at), r.state.Heard[r.cues[at].ID])
}

// doubts lists what a person should look at, with what the second hearing said.
func (r *run) doubts() []Doubt {
	list := []Doubt{}
	for _, doubt := range r.state.Doubts {
		if !doubt.Minor {
			doubt.Heard = r.state.Heard[doubt.Cue]
			list = append(list, doubt)
		}
	}
	return list
}

func (r *run) result() *Result {
	s := r.state
	result := &Result{Texts: map[int64]string{}, Changes: s.Changes, Doubts: r.doubts(), Names: r.names(),
		Stopped: s.Stopped, HeardMS: s.HeardMS, Clips: s.ClipsHeard}
	for _, cue := range r.cues {
		if text, ok := s.Texts[cue.ID]; ok && text != cue.Text {
			result.Texts[cue.ID] = text
		}
	}
	result.StartedAt = r.soundAfter(0)
	for _, round := range s.Rounds {
		round.Sound = r.soundAfter(round.Number)
		result.Rounds = append(result.Rounds, round)
	}
	return result
}

// soundAfter is the share of cues that were already right after a round, judged
// with everything the later rounds found out.
func (r *run) soundAfter(round int) float64 {
	if len(r.cues) == 0 {
		return 100
	}
	wrong := map[int64]bool{}
	for _, change := range r.state.Changes {
		if change.Round > round {
			wrong[change.Cue] = true
		}
	}
	for _, doubt := range r.doubts() {
		wrong[doubt.Cue] = true
	}
	return float64(len(r.cues)-len(wrong)) / float64(len(r.cues)) * 100
}
