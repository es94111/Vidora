package proofread

import (
	"cmp"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/ai"
)

const (
	// Recognisers invent words when a clip is too short to give them context.
	clipPadMS = 700
	clipMinMS = 6000
	clipMaxMS = 28000
	clipLimit = 60 // per round, unless the budget covers the whole recording
	// A recogniser can miss or invent a whole clip; another cut often helps.
	clipTries = 2
	// clipMisses is how many failures in a row mean the service is down.
	clipMisses = 3
	// openingShare is how much of the hearing budget the first round may spend
	// on places nobody has questioned yet; the rest waits for real doubts.
	openingShare = 0.6
	// Nobody says more than widestSecond in a second, counted in half-width
	// letters. A passage that lacks more than misplacedMS even so was said at some
	// other time.
	widestSecond = 40
	misplacedMS  = 3000
)

// Misplaced finds the cues that cannot have been said at the time they carry.
// Releases before v1.124.0 could lose the times of a long passage and leave all of
// it at a single moment, where the recording has something else.
func Misplaced(cues []Cue) map[int64]bool {
	found := map[int64]bool{}
	first, missing := 0, int64(0)
	for i, cue := range cues {
		end := cue.EndMS
		if i+1 < len(cues) {
			end = max(end, cues[i+1].StartMS)
		}
		missing += int64(ai.DisplayWidth(cue.Text))*1000/widestSecond - (end - cue.StartMS)
		if missing <= 0 {
			first, missing = i+1, 0
		} else if missing > misplacedMS {
			for ; first <= i; first++ {
				found[cues[first].ID] = true
			}
		}
	}
	return found
}

// planClips chooses what to hear again. Doubts come first, then the words that
// only listening can tell apart. With an independent
// recogniser the budget also covers unconfirmed repairs, then the kinds of words
// recognisers get wrong without anyone noticing (names, foreign words, numbers),
// then everything else, so a short recording is heard twice in full. A round goes
// listening twice at most; the second time is for clips that made no sense.
func (r *run) planClips() []Clip {
	s := r.state
	if r.tools.Listen == nil || s.Hearings >= 2 || s.Misses >= clipMisses {
		return nil
	}
	doubted := map[int64]bool{}
	for _, doubt := range s.Doubts {
		doubted[doubt.Cue] = true
	}
	contested := r.contested()
	type choice struct{ rank, at int }
	choices := []choice{}
	for i, cue := range r.cues {
		tries := s.Listened[cue.ID]
		if s.Heard[cue.ID] != "" || tries >= clipTries || cue.EndMS-cue.StartMS > clipMaxMS || tries == 0 && s.Hearings > 0 || r.options.Decided[cue.ID] || r.misplaced[cue.ID] {
			continue
		}
		if doubted[cue.ID] {
			choices = append(choices, choice{0, i})
		} else if contested[cue.ID] {
			choices = append(choices, choice{1, i})
		} else if r.tools.Independent {
			choices = append(choices, choice{r.risk(i), i})
		}
	}
	slices.SortStableFunc(choices, func(a, b choice) int { return cmp.Compare(a.rank, b.rank) })
	left := r.tools.ListenMS - s.HeardMS
	spare := left
	if s.Round == 1 && r.options.Rounds > 1 {
		spare = int64(float64(left) * openingShare)
	}
	limit := clipLimit
	if n := len(r.cues); n > 0 && r.tools.ListenMS >= r.cues[n-1].EndMS {
		limit = len(choices) // enough to hear all of it, so nobody counts
	}
	picked := []Clip{}
	for _, c := range choices {
		budget := spare
		if c.rank == 0 {
			budget = left
		}
		if next := joinClips(append(slices.Clone(picked), r.clipFor(c.at))); length(next) <= budget && len(next) <= limit {
			picked = next
		}
	}
	return picked
}

// risk ranks cues that sound plausible and may still be wrong.
func (r *run) risk(i int) int {
	cue := r.cues[i].ID
	for _, change := range r.state.Changes {
		if change.Cue == cue && !change.Heard {
			return 1
		}
	}
	text := r.text(i)
	for _, item := range r.state.Terms {
		if strings.Contains(fold(text), fold(item.Term)) {
			return 2
		}
	}
	rank := 4
	for _, item := range tokenize(text) {
		switch {
		case item.kind == word && r.chinese:
			return 2
		case item.kind == number:
			rank = 3
		}
	}
	return rank
}

func (r *run) clipFor(i int) Clip {
	cue := r.cues[i]
	pad := min(int64(clipPadMS*(1+3*r.state.Listened[cue.ID])), (clipMaxMS-cue.EndMS+cue.StartMS)/2)
	next := Clip{StartMS: cue.StartMS - pad, EndMS: cue.EndMS + pad}
	if short := clipMinMS - (next.EndMS - next.StartMS); short > 0 {
		next.StartMS -= short / 2
		next.EndMS += short - short/2
	}
	next.StartMS = max(0, next.StartMS)
	next.EndMS = min(next.EndMS, next.StartMS+clipMaxMS)
	return next
}

// joinClips sorts clips and joins those that touch, up to the longest clip.
func joinClips(clips []Clip) []Clip {
	slices.SortFunc(clips, func(a, b Clip) int { return cmp.Compare(a.StartMS, b.StartMS) })
	joined := []Clip{}
	for _, next := range clips {
		if last := len(joined) - 1; last >= 0 && next.StartMS <= joined[last].EndMS && max(next.EndMS, joined[last].EndMS)-joined[last].StartMS <= clipMaxMS {
			joined[last].EndMS = max(next.EndMS, joined[last].EndMS)
			continue
		}
		joined = append(joined, next)
	}
	return joined
}

func length(clips []Clip) int64 {
	total := int64(0)
	for _, clip := range clips {
		total += clip.EndMS - clip.StartMS
	}
	return total
}

// listen transcribes the next clips and stores what each cue sounded like. A
// clip that cannot be transcribed is skipped; its doubt simply stays open.
func (r *run) listen() error {
	s := r.state
	type hearing struct {
		text   string
		failed error
	}
	if s.Cursor < len(s.Clips) {
		heard, err := batch(r, "listen", len(s.Clips), func(i int) (hearing, error) {
			text, err := r.tools.Listen(s.Clips[i])
			if err != nil {
				return hearing{failed: err}, r.check()
			}
			return hearing{text: text}, nil
		})
		if err != nil {
			return err
		}
		for i, item := range heard {
			clip := s.Clips[s.Cursor-len(heard)+i]
			if item.failed != nil {
				s.Misses++
				for _, cue := range r.cues {
					if cue.StartMS >= clip.StartMS && cue.EndMS <= clip.EndMS {
						s.Listened[cue.ID]++
					}
				}
				r.note("第 %d 輪有一段錄音無法重聽（%.1f–%.1f 秒）：%v", s.Round,
					float64(clip.StartMS)/1000, float64(clip.EndMS)/1000, item.failed)
				continue
			}
			s.Misses = 0
			r.assign(clip, item.text)
			s.HeardMS += clip.EndMS - clip.StartMS
			s.ClipsHeard++
			s.Current.Listened++
		}
		if s.Misses >= clipMisses {
			r.note("語音服務連續失敗，這次不再重聽，只依前後文與讀音判斷。")
			s.Cursor = len(s.Clips)
		}
	}
	if s.Cursor >= len(s.Clips) {
		r.advance()
	}
	return nil
}

// assign divides what was heard among the cues of the clip. Both texts describe
// the same sound, so they are aligned by sound; the timing a service reports is
// often missing or too coarse for that.
func (r *run) assign(clip Clip, heard string) {
	s := r.state
	r.differs = nil
	spoken := tokenize(r.typeset(unmarked(heard, "")))
	at := content(spoken)
	units, owner := []token{}, []int{}
	first, last := -1, -1
	for i, cue := range r.cues {
		if cue.StartMS >= clip.EndMS || cue.EndMS <= clip.StartMS || r.misplaced[cue.ID] {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
		for _, item := range tokenize(r.text(i)) {
			if item.kind != gap {
				units, owner = append(units, item), append(owner, i)
			}
		}
	}
	if first < 0 {
		return
	}
	other := make([]token, len(at))
	for k, position := range at {
		other[k] = spoken[position]
	}
	match := alignTokens(units, other)
	for i := first; i <= last; i++ {
		cue := r.cues[i]
		// A cue the clip only grazes was not really heard.
		if cue.StartMS < clip.StartMS-clipPadMS/2 || cue.EndMS > clip.EndMS+clipPadMS/2 || s.Heard[cue.ID] != "" || r.misplaced[cue.ID] {
			continue
		}
		s.Listened[cue.ID]++
		low, high := len(at), -1
		for k, unit := range match {
			if unit >= 0 && owner[unit] == i {
				low, high = min(low, k), max(high, k)
			}
		}
		if high < 0 {
			r.unheard(cue)
			continue
		}
		// Words that match nothing belong to the cue whose own edge is missing.
		for match[low] != slices.Index(owner, i) && low > 0 && match[low-1] < 0 {
			low--
		}
		next := high + 1
		for next < len(at) && match[next] < 0 {
			next++
		}
		complete := match[high]+1 == len(owner) || owner[match[high]+1] != i
		dropped := next < len(at) && (match[next] == 0 || owner[match[next]-1] != owner[match[next]])
		if !complete || dropped {
			high = next - 1
		}
		s.Heard[cue.ID] = clipText(joinTokens(spoken[at[low]:at[high]+1]), 600)
	}
}

// unheard questions a cue that another recogniser found no trace of, twice.
// Recognisers fill silence with stock phrases that were never spoken.
func (r *run) unheard(cue Cue) {
	if !r.tools.Independent || r.state.Listened[cue.ID] < clipTries || len(content(tokenize(cue.Text))) < 3 {
		return
	}
	r.state.Doubts = slices.DeleteFunc(r.state.Doubts, func(d Doubt) bool { return d.Cue == cue.ID })
	r.state.Doubts = append(r.state.Doubts, Doubt{Cue: cue.ID, Round: r.state.Round, Reason: "重聽兩次都沒有聽到這句話，可能是辨識時多出來的"})
}

// alignTokens pairs each token of b with one of a, or -1. Both ends are free,
// because a clip starts and stops in the middle of the neighbouring speech.
func alignTokens(a, b []token) []int {
	const skip = 0.5
	match := make([]int, len(b))
	for j := range match {
		match[j] = -1
	}
	table, gains := make([][]float64, len(a)+1), make([][]float64, len(a))
	table[0] = make([]float64, len(b)+1)
	endA, endB := 0, 0
	for i := range a {
		table[i+1], gains[i] = make([]float64, len(b)+1), make([]float64, len(b))
		for j := range b {
			gains[i][j] = 1 - 2*tokenCost(a[i], b[j])
			score := max(table[i][j]+gains[i][j], table[i][j+1]-skip, table[i+1][j]-skip)
			table[i+1][j+1] = score
			if (i == len(a)-1 || j == len(b)-1) && score > table[endA][endB] {
				endA, endB = i+1, j+1
			}
		}
	}
	for i, j := endA, endB; i > 0 && j > 0; {
		switch table[i][j] {
		case table[i-1][j-1] + gains[i-1][j-1]:
			i, j = i-1, j-1
			match[j] = i
		case table[i-1][j] - skip:
			i--
		default:
			j--
		}
	}
	return match
}

func tokenCost(a, b token) float64 {
	switch {
	case a.key == b.key:
		return 0
	case a.kind == han && b.kind == han:
		return 0.1 + 0.9*unitCost(readings[[]rune(a.text)[0]], readings[[]rune(b.text)[0]])
	case a.kind == number && b.kind == number:
		return 0.8
	}
	return 1 - 0.8*soundAlike(a.text, b.text)
}
