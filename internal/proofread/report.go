package proofread

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kinds of report items.
const (
	KindChange = "change" // words the run repaired
	KindDoubt  = "doubt"  // words it could not settle
	KindName   = "name"   // a person's name whose spelling nothing vouches for
)

// Where an item stands in the transcript as it is now.
const (
	StatusOpen     = "open"     // waits for a person
	StatusMinor    = "minor"    // may be looked at
	StatusApplied  = "applied"  // the repair is in the transcript
	StatusReverted = "reverted" // a person put the original words back
	StatusKept     = "kept"     // a person confirmed the words
	StatusEdited   = "edited"   // a person wrote something else
)

// Report keeps what a run did and what it left open, for the person who reads
// the transcript next.
type Report struct {
	Limit       int     `json:"limit"`
	Stopped     string  `json:"stopped"`
	StartSound  float64 `json:"start_sound"`
	Rounds      []Round `json:"rounds"`
	HeardMS     int64   `json:"heard_ms"`
	Clips       int     `json:"clips"`
	Independent bool    `json:"independent"`
	Items       []Item  `json:"items"`
	// Cues fingerprints every cue as the run left it. A cue that reads
	// differently today was edited since.
	Cues map[int64]string `json:"cues"`
	// Settled lists cues a person had decided before the run; Names the
	// spellings a person confirmed.
	Settled []int64  `json:"settled"`
	Names   []string `json:"names"`
}

// Item is one entry of a report.
type Item struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Cue is where to listen; for a name, where it comes up first.
	Cue int64 `json:"cue"`
	// Before is the cue as first transcribed for a change, and as the run left
	// it for a doubt.
	Before     string `json:"before,omitempty"`
	After      string `json:"after,omitempty"` // a change: the cue as repaired
	Edits      []Edit `json:"edits,omitempty"`
	Quote      string `json:"quote,omitempty"`      // the words in question
	Suggestion string `json:"suggestion,omitempty"` // the whole cue as proposed
	Heard      string `json:"heard,omitempty"`      // what the second hearing made of it
	Reason     string `json:"reason,omitempty"`
	Kept       bool   `json:"kept,omitempty"`
	// Spellings are other ways the same name is written. One answer replaces them.
	Spellings []string `json:"spellings,omitempty"`
	// Offered are spellings only the second recogniser wrote.
	Offered []string `json:"offered,omitempty"`
	// Guess marks a word of which nobody but a model thinks that it is another one.
	Guess bool `json:"guess,omitempty"`
	// Only lists the cues in question when the words may be right in others.
	Only []int64 `json:"only,omitempty"`
	// Minor marks a doubt nothing else supports. It waits for nobody.
	Minor bool `json:"minor,omitempty"`
	// Apart marks a choice between two words that both belong in the video: the
	// answer holds for this place only.
	Apart bool `json:"apart,omitempty"`
	// Also lists the other cues with the same question. One answer settles them all.
	Also []int64 `json:"also,omitempty"`
}

// Edit is one repair inside a changed cue.
type Edit struct {
	Round  int    `json:"round"`
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
	Heard  bool   `json:"heard"`
}

// NewReport describes a finished run over the cues it was given. Spellings a
// person confirmed earlier are carried along.
func NewReport(cues []Cue, options Options, independent bool, names []string, result *Result) *Report {
	report := &Report{Limit: options.Rounds, Stopped: result.Stopped, StartSound: result.StartedAt, Rounds: result.Rounds,
		HeardMS: result.HeardMS, Clips: result.Clips, Independent: independent, Items: []Item{},
		Cues: map[int64]string{}, Settled: []int64{}, Names: names}
	add := func(item Item) {
		item.ID = digestOf(item.Kind, strconv.FormatInt(item.Cue, 10), item.Quote, item.Before, item.After, item.Suggestion, strings.Join(item.Spellings, "|"))
		report.Items = append(report.Items, item)
	}
	edits, left := map[int64][]Edit{}, map[int64]string{}
	for _, change := range result.Changes {
		edits[change.Cue] = append(edits[change.Cue], Edit{change.Round, change.From, change.To, change.Reason, change.Heard})
	}
	for _, cue := range cues {
		text := cue.Text
		if next, ok := result.Texts[cue.ID]; ok {
			text = next
		}
		left[cue.ID], report.Cues[cue.ID] = text, digestOf(text)
		if options.Decided[cue.ID] {
			report.Settled = append(report.Settled, cue.ID)
		}
		if text != cue.Text && len(edits[cue.ID]) > 0 {
			add(Item{Kind: KindChange, Cue: cue.ID, Before: cue.Text, After: text, Edits: edits[cue.ID]})
		}
	}
	for _, name := range result.Names {
		reason := "只聽得到讀音，請確認用字"
		if len(name.Spellings) > 0 {
			reason = fmt.Sprintf("同一個名字也寫成「%s」，讀音分不出來。確認「%s」寫對了，其他寫法會一起改；都不對就自己改。",
				strings.Join(name.Spellings, "」「"), name.Text)
		}
		if len(name.Heard) > 0 {
			reason = fmt.Sprintf("重聽時聽成「%s」，讀音分不出哪個才對。", strings.Join(name.Heard, "」「")) + "選一個，全片會一起改；都不對就自己改。"
		}
		only := []int64{}
		if name.Guess {
			where, change := fmt.Sprintf("辨識時有 %d 處都", len(name.Cues)), "全片會一起改"
			if name.Only {
				only, where, change = name.Cues, fmt.Sprintf("辨識時這 %d 處", len(name.Cues)), "這幾處會一起改"
			}
			if len(only) == 1 {
				where, change = "辨識時這一處", "只改這一處"
			}
			reason = fmt.Sprintf("%s寫成「%s」。AI 依前後文猜是「%s」，但沒有在錄音裡聽到。聽一下再選，%s。",
				where, name.Text, strings.Join(name.Spellings, "」「"), change)
		}
		add(Item{Kind: KindName, Cue: name.Cues[0], Quote: name.Text, Spellings: name.Spellings, Offered: name.Heard, Guess: name.Guess, Only: only, Reason: reason})
	}
	for i, doubt := range slices.Concat(result.Doubts, result.Minor) {
		add(Item{Kind: KindDoubt, Cue: doubt.Cue, Quote: doubt.Quote, Before: left[doubt.Cue], Minor: i >= len(result.Doubts),
			Suggestion: carry(doubt.Before, doubt.Suggestion, left[doubt.Cue]), Heard: doubt.Heard, Reason: doubt.Reason, Apart: doubt.Apart, Also: doubt.Also})
	}
	return report
}

// Suggested is the proposal as it would read in the cue's current text, or ""
// when that text has moved too far to tell where the proposal belongs.
func (item Item) Suggested(text string) string { return carry(item.Before, item.Suggestion, text) }

// carry repeats the wording changes between two versions in a third.
func carry(before, after, text string) string {
	if after == "" || text == before {
		return after
	}
	for _, h := range compare(before, after).hunks {
		if h.from == "" || standing(text, h.from) != 1 {
			return ""
		}
		text = respell(text, h.from, h.to)
	}
	return text
}

// Find returns the item with an id, or nil.
func (r *Report) Find(id string) *Item {
	for i := range r.Items {
		if r.Items[i].ID == id {
			return &r.Items[i]
		}
	}
	return nil
}

// Live reports whether the report still describes this transcript: a new
// transcription replaces every cue it knew.
func (r *Report) Live(texts map[int64]string) bool {
	for id := range r.Cues {
		if _, ok := texts[id]; ok {
			return true
		}
	}
	return false
}

// Tidy carries the report over to a transcript that was tidied after the run. Nobody
// edited those cues, so they still count as the run left them.
func (r *Report) Tidy(before, after map[int64]string, tidy func(string) string) {
	tidied := func(text string) string {
		if next := tidy(text); next != "" {
			return next
		}
		return text // the question is about a sound
	}
	for id, text := range after {
		if r.Cues[id] == digestOf(before[id]) {
			r.Cues[id] = digestOf(text)
		}
	}
	for i := range r.Items {
		item := &r.Items[i]
		if _, changed := after[item.Cue]; item.Kind != KindName && !changed && tidied(before[item.Cue]) != before[item.Cue] {
			continue // the cue was left as it is, and so is what is said about it
		}
		for _, text := range []*string{&item.Before, &item.After, &item.Suggestion} {
			*text = tidied(*text)
		}
		if quote := tidied(item.Quote); item.Kind == KindDoubt && !strings.Contains(item.Before, item.Quote) && strings.Contains(item.Before, quote) {
			item.Quote = quote
		}
		if item.Kind != KindName {
			continue
		}
		// A name keeps its characters: 十一 may be a person.
		for _, name := range append([]*string{&item.Quote}, pointers(item.Spellings, item.Offered)...) {
			if spaced := tidied(*name); squashSpace(spaced) == squashSpace(*name) {
				*name = spaced
			}
		}
	}
	// Two versions that only differed in what was tidied leave nothing to decide.
	r.Items = slices.DeleteFunc(r.Items, func(item Item) bool {
		return item.Kind == KindChange && item.Before == item.After || item.Kind == KindDoubt && item.Before != "" && item.Before == item.Suggestion
	})
}

func pointers(lists ...[]string) []*string {
	found := []*string{}
	for _, list := range lists {
		for at := range list {
			found = append(found, &list[at])
		}
	}
	return found
}

func squashSpace(text string) string { return strings.ReplaceAll(text, " ", "") }

// Asked are the names a person confirmed or is asked about, the other words in question,
// and the cues they stand in.
func (r *Report) Asked() (names, words []string, places []int64) {
	names = append(names, r.Names...)
	for _, item := range r.Items {
		switch {
		case item.Kind == KindName:
			names = append(append(names, item.forms()...), item.Offered...)
		case item.Quote != "":
			words, places = append(words, item.Quote), append(append(places, item.Cue), item.Also...)
		}
	}
	return names, words, places
}

// Status works out where an item stands from the transcript itself, so an edit
// made anywhere counts. It is "" once there is nothing left to decide about.
func (r *Report) Status(item Item, texts map[int64]string) string {
	if item.Kind == KindName {
		switch used := len(item.Places(texts)) > 0; {
		case item.Kept && used:
			return StatusKept
		case used:
			return StatusOpen
		}
		return StatusEdited
	}
	text, live := texts[item.Cue]
	untouched := digestOf(text) == r.Cues[item.Cue]
	questioned := item.Kind == KindDoubt && (untouched || item.stands(text))
	switch {
	case !live:
		return ""
	case item.Kind == KindChange && text == item.Before:
		return StatusReverted
	case item.Kind == KindChange && untouched:
		return StatusApplied
	case questioned && item.Kept:
		return StatusKept
	case questioned && item.Minor:
		return StatusMinor
	case questioned:
		return StatusOpen
	}
	return StatusEdited
}

// stands reports whether the words a doubt asks about survived an edit of their cue. The
// same characters elsewhere in it are not the ones in question.
func (item Item) stands(text string) bool {
	if item.Quote == "" || !strings.Contains(squash(text), squash(item.Quote)) {
		return false
	}
	asked, edits := compare(item.Before, item.Suggestion).hunks, compare(item.Before, text).hunks
	if item.Before == "" || item.Suggestion == "" || len(asked) == 0 {
		return true
	}
	return slices.ContainsFunc(asked, func(h hunk) bool {
		return !slices.ContainsFunc(edits, func(e hunk) bool {
			// Something put right before or behind the words leaves them as they were.
			return e.a0 < h.a1 && h.a0 < e.a1 || e.a0 == h.a0 && e.a1 == h.a1
		})
	})
}

// Rivals lists the other spellings of a name that the transcript still has, to
// the letter: REM and RE-M are two. What was only heard is offered although it has
// none, and so is a guess.
func (item Item) Rivals(texts map[int64]string) []string {
	return append(slices.DeleteFunc(slices.Clone(item.Spellings), func(name string) bool {
		if item.Guess {
			return false
		}
		for _, text := range texts {
			if standing(text, name) > 0 {
				return false
			}
		}
		return true
	}), slices.DeleteFunc(slices.Clone(item.Offered), func(name string) bool { return name == item.Quote })...)
}

// spelled are all the ways a name is written.
func (item Item) spelled() []string { return append([]string{item.Quote}, item.Spellings...) }

// forms are what to look for in the transcript. A word that is no name begins a
// sentence with a capital.
func (item Item) forms() []string {
	forms := item.spelled()
	if item.Guess {
		for _, word := range item.spelled() {
			if first := capital(word); !slices.Contains(forms, first) {
				forms = append(forms, first)
			}
		}
	}
	return forms
}

func capital(word string) string {
	first, size := utf8.DecodeRuneInString(word)
	return string(unicode.ToUpper(first)) + word[size:]
}

// Places lists the cues an item is about, in transcript order of their ids.
func (item Item) Places(texts map[int64]string) []int64 {
	places := []int64{}
	for id, text := range texts {
		here := func(name string) bool { return standing(text, name) > 0 }
		asked := len(item.Only) == 0 || slices.Contains(item.Only, id)
		if id == item.Cue && item.Kind != KindName || item.Kind == KindName && asked && slices.ContainsFunc(item.forms(), here) {
			places = append(places, id)
		}
	}
	slices.Sort(places)
	return places
}

// Open counts the items that wait for a person.
func (r *Report) Open(texts map[int64]string) int {
	open := 0
	for _, item := range r.Items {
		if r.Live(texts) && r.Status(item, texts) == StatusOpen {
			open++
		}
	}
	return open
}

// Decided lists the cues a person has settled: edited since the run, or
// confirmed as they are. Another run leaves them alone.
func (r *Report) Decided(texts map[int64]string) map[int64]bool {
	decided := map[int64]bool{}
	for _, id := range r.Settled {
		if _, live := texts[id]; live {
			decided[id] = true
		}
	}
	for id, text := range texts {
		if left, known := r.Cues[id]; known && left != digestOf(text) {
			decided[id] = true
		}
	}
	for _, item := range r.Items {
		if _, live := texts[item.Cue]; live && item.Kept && item.Kind == KindDoubt {
			decided[item.Cue] = true
		}
	}
	return decided
}

// Pair is a correction of some words, worth applying elsewhere too.
type Pair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// byEar reports a foreign word in Chinese characters that sound like it: 達利 for DALL-E.
func (p Pair) byEar() bool {
	return strings.ContainsFunc(p.From, isHan) && strings.ContainsFunc(p.To, isLatin) && soundAlike(p.From, p.To) >= alike
}

// Repairs lists the word corrections between two versions of a cue that are
// long enough to mean the same mistake in another place.
func Repairs(before, after string) []Pair {
	pairs := []Pair{}
	for _, h := range compare(before, after).hunks {
		pair := Pair{From: h.from, To: h.to}
		if sameElsewhere(h.from) && h.to != "" && !slices.Contains(pairs, pair) {
			pairs = append(pairs, pair)
		}
	}
	return pairs
}

// Respell replaces words that stand on their own, one pair after another.
func Respell(text string, pairs []Pair) string {
	for _, pair := range pairs {
		text = respell(text, pair.From, pair.To)
	}
	return text
}

// StillSays reports a correction of a few words, with no number or denial among them:
// a translation of the old wording can stay.
func StillSays(before, after string) bool {
	c, moved := compare(before, after), 0
	for _, h := range c.hunks {
		if changesFacts(h.from, h.to) {
			return false
		}
		moved += max(len(content(c.a[h.a0:h.a1])), len(content(c.b[h.b0:h.b1])))
	}
	return moved*3 <= max(3, len(content(c.a)))
}

// What a person can do with an item.
const (
	ActionAccept = "accept" // write the proposal, or a repair that was taken back
	ActionRevert = "revert" // take a repair back
	ActionKeep   = "keep"   // the words are right as they are
	ActionEdit   = "edit"   // write something else
	ActionReopen = "reopen" // undo a confirmation
)

// Decision is what a person chose for one item.
type Decision struct {
	Action string
	// Text is the cue, or the name, as the person writes it.
	Text string
	// Everywhere repeats the corrected words in the other cues; see Elsewhere.
	Everywhere bool
}

// Errors of a decision that cannot be carried out.
var (
	ErrUnsuitable = errors.New("proofread: the item does not offer this action")
	ErrNoText     = errors.New("proofread: the decision needs a text")
)

// Rewrite works out which cues a decision changes, and the word corrections
// behind them. It does not touch the report.
func (r *Report) Rewrite(item Item, d Decision, texts map[int64]string) (map[int64]string, []Pair, error) {
	changed := map[int64]string{}
	text, next := texts[item.Cue], strings.Join(strings.Fields(d.Text), " ")
	if d.Action == ActionKeep && len(item.Spellings) > 0 {
		d.Action, next = ActionEdit, item.Quote
	}
	switch {
	case (d.Action == ActionKeep || d.Action == ActionReopen) && item.Kind != KindChange:
		return changed, nil, nil
	case d.Action == ActionEdit && next == "":
		return nil, nil, ErrNoText
	case d.Action == ActionEdit && item.Kind == KindName:
		pairs := []Pair{}
		for _, name := range item.forms() {
			if name != next && !(item.Guess && name == capital(next)) {
				pairs = append(pairs, Pair{name, next})
			}
		}
		for _, id := range item.Places(texts) {
			text := texts[id]
			for _, pair := range pairs {
				text = respell(text, pair.From, pair.To)
			}
			if text != texts[id] {
				changed[id] = text
			}
		}
		return changed, pairs, nil
	case d.Action == ActionEdit:
	case d.Action == ActionAccept && item.Kind == KindDoubt:
		next = item.Suggested(text)
	case d.Action == ActionAccept && item.Kind == KindChange:
		next = carry(item.Before, item.After, text)
	case d.Action == ActionRevert && item.Kind == KindChange:
		next = carry(item.After, item.Before, text)
	default:
		return nil, nil, ErrUnsuitable
	}
	if next == "" {
		return nil, nil, ErrUnsuitable
	}
	if next != text {
		changed[item.Cue] = next
	}
	pairs := Repairs(text, next)
	if d.Everywhere {
		for id, other := range r.Elsewhere(item, pairs, texts, d.Action == ActionEdit) {
			changed[id] = other
		}
	}
	return changed, pairs, nil
}

// Elsewhere repeats word corrections in the other cues that contain the same
// words and returns those cues as they would read. A proposal holds where the run had
// the same question, and for a foreign word spelled by ear wherever it stands: the
// everyday words of one sentence may be right in the next. Whoever writes the correction
// can have all of them. Words that both belong in the video are never replaced all at once.
func (r *Report) Elsewhere(item Item, pairs []Pair, texts map[int64]string, all bool) map[int64]string {
	changed := map[int64]string{}
	if item.Apart {
		return changed
	}
	for id, text := range texts {
		next := text
		for _, pair := range pairs {
			if all || slices.Contains(item.Also, id) || pair.byEar() {
				next = respell(next, pair.From, pair.To)
			}
		}
		if id != item.Cue && next != text {
			changed[id] = next
		}
	}
	return changed
}

// respell replaces words and leaves the places that already read right alone, when
// the right spelling contains the wrong one.
func respell(text, from, to string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		_, size := utf8.DecodeRuneInString(text[i:])
		next := text[i : i+size]
		at := func(words string) bool {
			return words != "" && strings.HasPrefix(text[i:], words) && standsAlone(text, i, i+len(words))
		}
		if right := at(to); at(from) && !(right && len(to) > len(from)) {
			next, size = to, len(from)
		} else if right {
			next, size = to, len(to)
		}
		out.WriteString(next)
		i += size
	}
	return out.String()
}

// standing counts the places where words stand on their own: there is no Mark in
// Marketing.
func standing(text, words string) int {
	count := 0
	for start := 0; words != ""; start += len(words) {
		at := strings.Index(text[start:], words)
		if at < 0 {
			break
		}
		if start += at; standsAlone(text, start, start+len(words)) {
			count++
		}
	}
	return count
}

// standsAlone reports that no letter goes on where the words begin or end. Chinese
// has no spaces, so there any place will do.
func standsAlone(text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	first, _ := utf8.DecodeRuneInString(text[start:end])
	last, _ := utf8.DecodeLastRuneInString(text[start:end])
	after, _ := utf8.DecodeRuneInString(text[end:])
	return !(spelledOut(before) && spelledOut(first)) && !(spelledOut(last) && spelledOut(after))
}

// spelledOut reports a character of a script that puts spaces between words.
func spelledOut(r rune) bool {
	return unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic) || unicode.IsDigit(r)
}

// Record keeps the part of a decision that the transcript itself does not show:
// that a person vouches for the words as they stand.
func (r *Report) Record(id string, d Decision) {
	item := r.Find(id)
	if item == nil || item.Kind == KindChange {
		return
	}
	if item.Kind == KindName {
		r.Names = slices.DeleteFunc(r.Names, func(name string) bool { return name == item.Quote })
		if next := strings.Join(strings.Fields(d.Text), " "); d.Action == ActionEdit && next != "" {
			if len(item.Spellings)+len(item.Offered) > 0 { // for the question to come back with, should the answer be taken back
				item.Spellings = slices.DeleteFunc(item.spelled(), func(name string) bool { return name == next })
			}
			item.Quote = next
		}
		if d.Action != ActionReopen {
			r.Names = append(r.Names, item.Quote)
		}
	}
	item.Kept = d.Action != ActionReopen
}

// Part is a stretch of a cue. A changed part replaces the words in Was; either
// side can be empty.
type Part struct {
	Text    string `json:"text"`
	Was     string `json:"was,omitempty"`
	Changed bool   `json:"changed,omitempty"`
}

// Parts shows a new version of a cue with its wording changes marked.
func Parts(before, after string) []Part {
	c := compare(before, after)
	parts := []Part{}
	add := func(tokens []token) {
		if text := written(tokens); text != "" {
			parts = append(parts, Part{Text: text})
		}
	}
	at := 0
	for _, h := range c.hunks {
		_, now := c.places(h)
		add(c.b[at:now.first])
		parts = append(parts, Part{Text: h.to, Was: h.from, Changed: true})
		at = now.last
	}
	add(c.b[at:])
	return parts
}
