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
//     those places only;
//  6. check:  repairs that rest on context alone are compared with the first
//     wording once more when the passage around them has changed since, and taken
//     back when they lose.
//
// A model that reads the same text again mostly repeats itself or argues with
// itself. The whole transcript is therefore read twice, and again only as long as
// that keeps paying. Other rounds look at the places where something is new: a
// repair next to them or another hearing. The run ends when there is no such place,
// and never exceeds the round limit. What could
// not be settled is reported as a doubt for a person when there is a choice to
// make, and counted otherwise.
package proofread

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/textlayout"
)

// MaxRounds is the most rounds one run may take.
const MaxRounds = ai.MaxCorrectionPasses

// Reasons a run ended.
const (
	StoppedClean = "clean" // nothing new was left to look at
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
	// Advice is the owner's dictionary for the proofreading. What stands in From is usually
	// To in his recordings, and the sentence tells. The same word twice is right as it stands.
	Advice []Pair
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
	Step   string // brief, read, judge, listen, study or check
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
	// Minor doubts are one model's word against the transcript. They ask for
	// another look, and for a person only when the recording or a name is behind
	// them.
	Minor bool `json:"minor,omitempty"`
	// Apart doubts choose between two words that both belong in the recording, so
	// the answer for one place says nothing about the next.
	Apart bool `json:"apart,omitempty"`
	// Also lists the other cues with the same question, which is asked once.
	Also []int64 `json:"also,omitempty"`
}

// Name is a person's name in the transcript. Its sound was heard, but nothing
// says how it is written, so a person confirms it once.
type Name struct {
	Text string `json:"text"`
	// Spellings are the other ways the recogniser wrote what sounds like the same
	// name. Nothing tells which one is right.
	Spellings []string `json:"spellings,omitempty"`
	// Heard are ways only the second recogniser wrote it.
	Heard []string `json:"heard,omitempty"`
	Cues  []int64  `json:"cues"`
	// Guess says that only a model takes the word for the other one: nothing in the
	// recording speaks for that.
	Guess bool `json:"guess,omitempty"`
	// Only says that the question is about these cues, and the word may be right in others.
	Only bool `json:"only,omitempty"`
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
	Minor     []Doubt // doubts without anything behind them: nobody is asked
	Stopped   string
	StartedAt float64 // share of sound cues before round one
	HeardMS   int64
	Clips     int
}

func digestOf(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:8])
}

// Digest fingerprints the transcript a state belongs to, and what a person decided
// about it.
func Digest(cues []Cue, options Options) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "v2\x1f%d\x1f", options.Rounds)
	for _, cue := range cues {
		fmt.Fprintf(hash, "%d\x1f%d\x1f%s\x1f%t\x1e", cue.ID, cue.StartMS, cue.Text, options.Decided[cue.ID])
	}
	return hex.EncodeToString(hash.Sum(nil))[:32]
}

// phases of a round, in order.
const (
	phaseBrief  = "brief"
	phaseUnite  = "unite"
	phaseRead   = "read"
	phaseJudge  = "judge"
	phaseListen = "listen"
	phaseDone   = "done"
)

// State is everything needed to resume after a restart. It is saved after each
// call to a paid service.
type State struct {
	Digest     string            `json:"digest"`
	Round      int               `json:"round"`
	Phase      string            `json:"phase"`
	Cursor     int               `json:"cursor"`
	Topic      string            `json:"topic"`
	Terms      []term            `json:"terms"`
	People     []string          `json:"people"`
	Spellings  [][]string        `json:"spellings"` // names the recogniser wrote in several ways
	Pairs      map[string]string `json:"pairs"`     // what two words that sound alike are: pickOne, pickForm or pickTwo
	Guesses    []Pair            `json:"guesses"`   // words the recogniser wrote, and what a model takes them for
	Known      []Pair            `json:"known"`     // words that are one word throughout the talk
	Votes      map[string]votes  `json:"votes"`     // what it says in which cue, for each pair somebody has looked at
	Texts      map[int64]string  `json:"texts"`
	Studying   bool              `json:"studying"` // the second half of a round
	Checking   bool              `json:"checking"` // the round's repairs are compared again
	Hearings   int               `json:"hearings"` // times this round went listening
	Whole      bool              `json:"whole"`    // the round reads the whole transcript
	Open       []int64           `json:"open"`     // cues the reading in progress covers
	Ideas      []idea            `json:"ideas"`
	Flags      []flag            `json:"flags"`
	Clips      []Clip            `json:"clips"`
	Heard      map[int64]string  `json:"heard"`    // second hearing of a cue
	Listened   map[int64]int     `json:"listened"` // how often a clip covered the cue
	Misses     int               `json:"misses"`   // clips that failed in a row
	HeardMS    int64             `json:"heard_ms"`
	ClipsHeard int               `json:"clips_heard"`
	Refused    map[string]bool   `json:"refused"`
	Upheld     map[string]bool   `json:"upheld,omitempty"` // words the judge kept somewhere, see settled
	Tried      map[int64]string  `json:"tried"`            // evidence a cue was last studied with
	Read       map[int64]string  `json:"read"`             // passage a cue was last read in
	Judged     map[int64]string  `json:"judged"`           // passage this round's repairs were judged in
	Tidied     map[int64]int     `json:"tidied"`
	Current    Round             `json:"current"`
	Rounds     []Round           `json:"rounds"`
	Changes    []Change          `json:"changes"`
	Doubts     []Doubt           `json:"doubts"`
	Stopped    string            `json:"stopped"`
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
	fromEcho    = "echo"  // words nobody questioned at this place, but elsewhere or in other recordings
	fromTable   = "table" // two words that are often taken for each other
	fromHearing = "heard" // what the second hearing wrote instead
	fromRecord  = "first" // what the recogniser wrote before the run changed it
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
	wrote   []string        // the cues as the recogniser wrote them, see spaced
	forms   map[string]form // every word it wrote
	differs map[string]int  // what the second hearing has instead, see proven
	mark    int             // changes made before the settling in progress
	// misplaced cues are read, but the recording has something else at their time.
	misplaced map[int64]bool
	noting    sync.Mutex

	guard      []confusion       // words the owner calls right
	personal   []string          // what a request says of the owner's words, see background
	confusions []confusion       // see table
	kinds      map[string]string // see listed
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
	r.index()
	r.misplaced = Misplaced(r.cues)
	r.chinese = r.isChinese()
	for _, pair := range options.Advice {
		if word := taken(pair.To, pair.To); !slices.ContainsFunc(r.guard, word.same) {
			r.guard = append(r.guard, word)
		}
	}
	r.personal = r.ownWords()
	r.confusions, r.kinds = r.table(), map[string]string{}
	for _, c := range r.confusions {
		r.kinds[listKey(c.wrong, c.right)] = c.kind
	}
	digest := Digest(cues, options)
	r.state = saved
	if saved == nil || saved.Digest != digest {
		r.state = &State{Digest: digest}
		r.startRound(1)
	}
	for _, pair := range r.state.Known {
		r.learn(pair)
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
		case phaseUnite:
			err = r.unite()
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
// written in Traditional characters and full-width marks from the start, and terms
// that every recogniser gets wrong are put right: that needs no judgement, and the
// readings can then concentrate on what was misheard here.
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
	if s.Upheld == nil {
		s.Upheld = map[string]bool{}
	}
	if s.Tried == nil {
		s.Tried = map[int64]string{}
	}
	if s.Pairs == nil {
		s.Pairs = map[string]string{}
	}
	if s.Votes == nil {
		s.Votes = map[string]votes{}
	}
	if s.Read == nil {
		s.Read = map[int64]string{}
	}
	if s.Judged == nil {
		s.Judged = map[int64]string{}
	}
	if s.Tidied == nil {
		s.Tidied = map[int64]int{}
	}
	if s.Texts != nil {
		return
	}
	s.Texts = map[int64]string{}
	rules, targets := []corrections.Rule{}, map[string]string{}
	for _, term := range r.options.Dictionary {
		rules, targets[term.Source] = append(rules, corrections.Rule{Source: term.Source, Target: term.Target}), term.Target
	}
	book := corrections.Compile(rules)
	for i, cue := range r.cues {
		ruled, counts := book.Apply(r.original(i))
		text, changed := known(r.confusions, ruled)
		if text == cue.Text || r.options.Decided[cue.ID] {
			continue
		}
		s.Texts[cue.ID] = text
		for _, source := range slices.Sorted(maps.Keys(counts)) {
			s.Changes = append(s.Changes, Change{Cue: cue.ID, Round: s.Round, From: source, To: targets[source], Reason: "你的轉錄錯誤辭典"})
			s.Current.Fixed++
		}
		for _, pair := range changed {
			s.Changes = append(s.Changes, Change{Cue: cue.ID, Round: s.Round, From: pair.From, To: pair.To, Reason: "辨識時常見的錯"})
			s.Current.Fixed++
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
		return textlayout.Punctuate(textlayout.Traditional(text))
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

// yield is how many cues in a hundred two readings of the whole transcript have
// to repair to be followed by another one. In a poor transcript a word often makes
// sense only once its neighbours are right, so one lean reading proves nothing. In
// a good one the third finds next to nothing and argues with what is right.
const yield = 4

// startRound begins a pass over the whole transcript, or over the places where
// something is new.
func (r *run) startRound(number int) {
	s := r.state
	s.Whole = number <= 2 || s.Whole && (s.Rounds[number-3].Fixed+s.Rounds[number-2].Fixed)*100 >= yield*len(r.cues)
	s.Round, s.Current, s.Cursor = number, Round{Number: number}, 0
	s.Studying, s.Checking, s.Hearings, s.Judged = false, false, 0, map[int64]string{}
	s.Phase, s.Open = phaseUnite, r.fresh()
	if s.Whole {
		s.Open = r.allIDs()
	}
	if number <= 2 {
		// The spellings collected from the raw transcript may be wrong
		// themselves; the second round collects them again with what is known by
		// then.
		s.Phase, s.Terms, s.People = phaseBrief, nil, nil
	}
}

// advance moves on after proposals were settled or clips were heard: listen to
// what is in doubt, weigh what was heard, check the repairs, close the round.
func (r *run) advance() {
	s := r.state
	s.Cursor, s.Ideas, s.Flags, s.Clips = 0, nil, nil, nil
	r.overrule()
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
	if s.Ideas = r.recheck(); len(s.Ideas) > 0 {
		s.Phase, s.Checking = phaseJudge, true
		return
	}
	r.finishRound()
}

// finishRound closes the round. Another one is only worth its cost when it has
// something new to work with. One reading can miss what a second look finds,
// though, so the first round never ends the run unless it is the only one.
func (r *run) finishRound() {
	s := r.state
	s.Current.Doubts = len(r.doubts())
	s.Rounds = append(s.Rounds, s.Current)
	r.note("第 %d／%d 輪完成：修正 %d 處用字，另調整 %d 段標點，重聽 %d 段錄音，還有 %d 處存疑。",
		s.Round, r.options.Rounds, s.Current.Fixed, s.Current.Tidied, s.Current.Listened, s.Current.Doubts)
	s.Hearings = 0
	switch last := s.Round >= r.options.Rounds; {
	case !last && (s.Round == 1 || len(r.fresh()) > 0 || len(r.planClips()) > 0):
		r.startRound(s.Round + 1)
	case last && s.Current.Fixed > 0:
		s.Phase, s.Stopped = phaseDone, StoppedLimit
	default:
		s.Phase, s.Stopped = phaseDone, StoppedClean
	}
}

// fresh lists the cues that read differently than when a reader last saw them:
// they or a neighbour were repaired, or the recording was heard to say something
// else.
func (r *run) fresh() []int64 {
	ids := []int64{}
	for i, cue := range r.cues {
		if r.state.Read[cue.ID] != r.passage(i) && !r.options.Decided[cue.ID] {
			ids = append(ids, cue.ID)
		}
	}
	return ids
}

// passage identifies the wording of a cue and its neighbours, and what the second
// hearing has against it.
func (r *run) passage(at int) string {
	return digestOf(squash(r.text(at-1)), squash(r.text(at)), squash(r.text(at+1)), r.heard(at))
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

func (r *run) result() *Result {
	s := r.state
	result := &Result{Texts: map[int64]string{}, Changes: s.Changes, Doubts: r.doubts(), Names: r.names(),
		Minor: r.minor(), Stopped: s.Stopped, HeardMS: s.HeardMS, Clips: s.ClipsHeard}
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
	for _, doubt := range r.open() {
		wrong[doubt.Cue] = true
	}
	for _, name := range r.names() {
		for _, cue := range name.Cues {
			wrong[cue] = wrong[cue] || name.Only
		}
	}
	return float64(len(r.cues)-len(wrong)) / float64(len(r.cues)) * 100
}
