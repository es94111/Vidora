package proofread

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// Abbreviations are spoken letter by letter, and recognisers are poor at letters: VAH turns
// into V H, BH or VAL. Two of them drop the same letter, so that they agree proves little.
// Which abbreviations a talk has shows in the whole of it, and which one is meant here in the
// sentence. All of this takes a second recogniser.

// initials matches an abbreviation however it was divided: VAH, V H, V.A.L.
var initials = regexp.MustCompile(`^[A-Z](?:[ .]{0,2}[A-Z]){0,4}\.?$`)

// spelt returns the letters of an abbreviation, or "".
func spelt(words string) string {
	if words = strings.TrimSpace(bare(words)); !initials.MatchString(words) {
		return ""
	}
	return strings.NewReplacer(" ", "", ".", "").Replace(words)
}

// belongs reports an abbreviation this talk is known to have: the owner or the title has it, or
// the overview lists it.
func (r *run) belongs(letters string) bool {
	return r.owned(letters) || r.vouched(letters) || slices.ContainsFunc(r.state.Terms, func(t term) bool {
		return slices.ContainsFunc(tokenize(t.Term), func(item token) bool { return spelt(item.text) == letters })
	})
}

// established reports one that somebody wrote, or that the recognisers wrote again and again.
func (r *run) established(letters string) bool {
	if r.owned(letters) || r.vouched(letters) {
		return true
	}
	count := 0
	for _, cue := range r.cues {
		if spells(letters, cue.Text) || spells(letters, r.state.Heard[cue.ID]) {
			count++
		}
	}
	return count >= kept && r.belongs(letters)
}

// abbreviation reports a change of one abbreviation to another that may be written, and whether
// it was heard. This talk has to have it. Where the judge prefers it, the second hearing has to be
// closer to it, or what stands there is what is left of it when a letter gets lost or is taken
// for one that rhymes, and no abbreviation of the talk itself. Where the judge cannot tell, both
// have to be true.
func (r *run) abbreviation(cue int64, c comparison, h hunk, verdict string) (admitted, heard bool) {
	from, to := spelt(h.from), spelt(h.to)
	if !r.tools.Independent || from == "" || len(to) < 2 || !r.established(to) {
		return false, false
	}
	heard = c.closer(h, r.state.Heard[cue]) > 0
	garbled := garbles(from, to) && !r.own(from, to)
	return verdict == pickNew && (heard || garbled) || verdict == pickUnsure && heard && garbled, heard
}

// own reports an abbreviation this talk has, whatever the overview lists: it stands at a few places
// that nothing speaks against, and nothing does where nobody has listened yet. Letters that rhyme
// turn into the same ones only by chance, but a letter is lost by both recognisers now and then, so
// there they have to agree more often than not.
func (r *run) own(from, to string) bool {
	written, places, both := r.seconded(from)
	return r.belongs(from) || written-(places-both) >= kept && (places == 0 || len(from) == len(to) || both*2 > places)
}

// garbles reports letters that a recogniser may write for the others: one is missing at most, and
// some sound nearly like the ones in their place. No recording tells B, D, P, T and V apart: the
// PBD of one talk came out as PPD, PPT, PTT, PVD and PVT. A single letter is too little to tell.
func garbles(from, to string) bool {
	const rhyming = "BDPTV"
	at := 0
	for i := 0; i < len(to) && at < len(from); i++ {
		if to[i] == from[at] || strings.IndexByte(rhyming, to[i]) >= 0 && strings.IndexByte(rhyming, from[at]) >= 0 {
			at++
		}
	}
	return len(from) > 1 && at == len(from) && len(to) <= len(from)+1
}

// meant completes what the second recogniser has left of an abbreviation, where the transcript has
// another one at that place and this talk has just one it may be. The judge is to choose between VAL
// and VAH, not between VAL and VH. Everything else stays the way it was heard.
func (r *run) meant(text, heard string) string {
	if !r.tools.Independent {
		return heard
	}
	c, at := compare(text, heard), 0
	var out strings.Builder
	for _, h := range c.hunks {
		if whole := r.whole(h); whole != "" {
			out.WriteString(written(c.b[at:h.b0]) + whole)
			at = h.b1
		}
	}
	return out.String() + written(c.b[at:])
}

// whole is the only abbreviation of the talk that the letters heard may be left of, or "".
func (r *run) whole(h hunk) string {
	from, letters := spelt(h.from), spelt(h.to)
	if len(from) < 2 || len(letters) < 2 {
		return ""
	}
	known := map[string]bool{}
	for _, item := range r.state.Terms {
		for _, part := range tokenize(item.Term) {
			if whole := spelt(part.text); whole != "" && garbles(letters, whole) && !r.own(letters, whole) && r.established(whole) {
				known[whole] = true
			}
		}
	}
	for whole := range known {
		if len(known) == 1 {
			return whole
		}
	}
	return ""
}

// seconded counts the cues in which an abbreviation was written, those of them that somebody has
// listened to again, and those in which both recognisers wrote it.
func (r *run) seconded(letters string) (written, places, both int) {
	for _, cue := range r.cues {
		if !spells(letters, cue.Text) {
			continue
		}
		written++
		if heard := r.state.Heard[cue.ID]; heard != "" {
			places++
			if spells(letters, heard) {
				both++
			}
		}
	}
	return written, places, both
}

// expected reports an abbreviation of this talk in the place of one it does not seem to have.
// Even when the recording speaks against it a person should have a look.
func (r *run) expected(h hunk) bool {
	from, to := spelt(h.from), spelt(h.to)
	if !r.tools.Independent || from == "" || len(to) < 2 || !r.established(to) || r.belongs(from) {
		return false
	}
	_, _, both := r.seconded(from)
	return both < kept
}

// proven reports words the second recogniser mostly writes for these: 低形態 is what one of them
// makes of D 形態. Where the other one falls for it once as well, that is no second opinion.
func (r *run) proven(from, to string) bool {
	if !r.tools.Independent {
		return false
	}
	if r.differs == nil {
		r.differs = map[string]int{}
		for i, cue := range r.cues {
			if heard := r.state.Heard[cue.ID]; heard != "" {
				for _, h := range compare(r.original(i), heard).hunks {
					r.differs[swapped(h.from, h.to)]++
				}
			}
		}
	}
	differ, agree := r.differs[swapped(from, to)], 0
	if differ < 2 {
		return false
	}
	for i, cue := range r.cues {
		if spells(from, r.original(i)) && spells(from, r.state.Heard[cue.ID]) {
			agree++
		}
	}
	return differ > agree
}

// settled reports such a mishearing that the judge has found at most of the places, and nowhere
// kept the first words. It need not be sure of every single one then.
func (r *run) settled(from, to string) bool {
	found := map[int64]bool{}
	for _, change := range r.state.Changes {
		if swapped(change.From, change.To) == swapped(from, to) {
			found[change.Cue] = true
		}
	}
	return len(found) >= kept && !r.state.Upheld[swapped(from, to)] && r.proven(from, to) && len(found)*2 > r.differs[swapped(from, to)]
}

func swapped(from, to string) string { return fold(from) + "|" + fold(to) }

// closer tells which of two abbreviations is more like the letters that the second hearing has
// in their place: positive for the new one, negative for the one that stands there.
func (c comparison) closer(h hunk, heard string) int {
	said, found := undivided(joinTokens(c.a)), []string{}
	heard = undivided(heard)
	for _, words := range compare(said, heard).facing(keysOf(undivided(h.from))) {
		if spelt(words) != "" {
			found = append(found, letters(words))
		}
	}
	if len(found) == 0 { // the words around them were heard differently as well
		others := keysOf(said)
		for _, item := range tokenize(heard) {
			if spelt(item.text) != "" && (item.key == letters(h.from) || !slices.Contains(others, item.key)) {
				found = append(found, item.key)
			}
		}
	}
	likeness := func(words string) float64 {
		most := 0.0
		for _, other := range found {
			most = max(most, 1-float64(edits(letters(words), other))/float64(max(len(letters(words)), len(other))))
		}
		return most
	}
	return cmp.Compare(likeness(h.to), likeness(h.from))
}

var divided = regexp.MustCompile(`\b[A-Z](?:(?:\. ?| )[A-Z]){1,4}\b`)

// undivided writes V A L and V.A.L. as one word.
func undivided(text string) string {
	return divided.ReplaceAllStringFunc(text, func(words string) string { return strings.NewReplacer(" ", "", ".", "").Replace(words) })
}

func letters(words string) string { return strings.ToLower(strings.Join(keysOf(words), "")) }

// edits counts the letters to change, add or drop.
func edits(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		previous := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			previous, row[j+1] = row[j+1], min(row[j+1]+1, row[j]+1, previous+cost)
		}
	}
	return row[len(b)]
}
