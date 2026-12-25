package ai

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Evidence finds the lines of a talk that say what an answer says. Models copy most
// times correctly, but now and then one points to another passage or behind the end of
// the video, and nobody notices before clicking on it.
type Evidence struct {
	rows   []map[string]any // by time
	found  map[string][]int // the rows a term stands in
	weight map[string]float64
	end    int // of the video in seconds, 0 when unknown
}

const (
	// An answer retells a talk in its own words. A passage with this much of them is
	// where they come from, if there is no other clue.
	likelyPassage = 0.4
	// Similar words alone are no reason to doubt a time the model copied: judged by
	// meaning, one such correction in four was wrong. Only a passage that says most of it
	// against a time beside which next to nothing of it is said overrules the model.
	surePassage = 0.6
	hardlyAny   = 0.3
	// fewestTerms is what a claim must have in common with the talk to be looked for.
	fewestTerms = 3
	// besideSeconds is how far from its time a claim may be said.
	besideSeconds = 10
	// maxAnswerSources bounds the lines listed below an answer.
	maxAnswerSources = 12
)

const markTime = `(?:\d{1,3}:)?\d{1,3}:\d{2}`

var (
	// Square brackets with nothing but times are what the prompt asks for. A clock in the
	// text, such as （早上 8:30）, is none of them.
	answerMark = regexp.MustCompile(`[\[［]\s*` + markTime + `(?:\s*[–—~～、,，;；至到-]\s*` + markTime + `)*\s*[\]］]`)
	answerSpan = regexp.MustCompile(`(` + markTime + `)(?:\s*[–—~～至到-]\s*(` + markTime + `))?`)
	heading    = regexp.MustCompile(`^\s*#{1,6}\s`)
	statement  = regexp.MustCompile(`[^。！？!?\n]+`)
)

// IndexEvidence prepares the lines of a talk, in both languages if there are two.
func IndexEvidence(segments []map[string]any, durationMS int64) *Evidence {
	e := &Evidence{rows: slices.Clone(segments), found: map[string][]int{}, weight: map[string]float64{}, end: int(durationMS / 1000)}
	slices.SortStableFunc(e.rows, func(a, b map[string]any) int { return cmp.Compare(intOf(a["start_ms"]), intOf(b["start_ms"])) })
	for i, row := range e.rows {
		for _, term := range tokens(textOf(row["source_text"]) + "\n" + textOf(row["translated_text"])) {
			if at := e.found[term]; len(at) == 0 || at[len(at)-1] != i {
				e.found[term] = append(at, i)
			}
		}
	}
	for term, at := range e.found {
		e.weight[term] = math.Log(1 + float64(len(e.rows))/float64(1+len(at)))
	}
	return e
}

// Ground corrects the times in an answer and returns the lines it rests on, by time. A
// time behind the end of the video goes when nothing in the talk explains it.
func (e *Evidence) Ground(answer string) (string, []map[string]any) {
	lines, code, timed, cited := strings.Split(answer, "\n"), false, false, []int{}
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			code = !code
		}
		marks := answerMark.FindAllStringIndex(line, -1)
		if code || len(marks) == 0 || len(e.rows) == 0 {
			continue
		}
		timed = true
		var out strings.Builder
		at := 0
		for k, mark := range marks {
			next := len(line)
			if k+1 < len(marks) {
				next = marks[k+1][0]
			}
			claim := e.claim(line[at:mark[0]])
			if heading.MatchString(line) {
				claim = e.claim(section(lines, i))
			} else if len(claim) < fewestTerms {
				claim = e.claim(line[at:next])
			}
			text, rows := e.correct(line[mark[0]:mark[1]], claim)
			before := line[at:mark[0]]
			if text == "" {
				before = strings.TrimRight(before, " ")
			}
			out.WriteString(before + text)
			at, cited = mark[1], append(cited, rows...)
		}
		lines[i] = out.String() + line[at:]
	}
	if !timed {
		for _, said := range statement.FindAllString(answer, -1) {
			if claim := e.claim(said); len(claim) >= fewestTerms {
				if from, to, share := e.passage(claim, 2*besideSeconds); share >= likelyPassage {
					cited = append(cited, e.saying(claim, from, to)...)
				}
			}
		}
	}
	return strings.Join(lines, "\n"), e.sources(cited)
}

// sources lists the lines an answer rests on, those of its first statements when there
// are too many.
func (e *Evidence) sources(cited []int) []map[string]any {
	rows := []int{}
	for _, row := range cited {
		if len(rows) < maxAnswerSources && !slices.Contains(rows, row) {
			rows = append(rows, row)
		}
	}
	slices.Sort(rows)
	sources := make([]map[string]any, len(rows))
	for i, row := range rows {
		sources[i] = e.rows[row]
	}
	return sources
}

// section is a heading with everything up to the next one.
func section(lines []string, at int) string {
	end := at + 1
	for end < len(lines) && !heading.MatchString(lines[end]) {
		end++
	}
	return strings.Join(lines[at:end], "\n")
}

// claim lists what a statement has in common with the talk.
func (e *Evidence) claim(text string) []string {
	terms := []string{}
	for _, term := range tokens(answerMark.ReplaceAllString(text, " ")) {
		if e.weight[term] > 0 && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	return terms
}

// correct checks the times in one pair of brackets against what is said beside them.
func (e *Evidence) correct(mark string, claim []string) (string, []int) {
	type span struct{ from, to int }
	spans, late, long := []span{}, false, 0
	for _, m := range answerSpan.FindAllStringSubmatch(mark, -1) {
		s := span{from: clockSeconds(m[1])}
		s.to = s.from
		if m[2] != "" {
			s.to = max(s.from, clockSeconds(m[2]))
			long = max(long, min(max(s.to-s.from, 30), 120))
		}
		late = late || s.from < 0 || e.end > 0 && s.from > e.end+2
		spans = append(spans, s)
	}
	first, last, best := e.passage(claim, max(long, besideSeconds))
	cited := e.share(claim, func(from, to int) bool {
		return slices.ContainsFunc(spans, func(s span) bool { return from <= s.to+besideSeconds && to >= s.from-besideSeconds })
	})
	enough := len(claim) >= fewestTerms
	if late && !(enough && best >= likelyPassage) {
		return "", nil
	}
	if late || enough && best >= surePassage && cited <= hardlyAny {
		rows := e.saying(claim, first, last)
		text := Timestamp(e.rows[rows[0]]["start_ms"])
		if long > 0 {
			text += "–" + Timestamp(e.rows[rows[len(rows)-1]]["end_ms"])
		}
		return "[" + text + "]", rows
	}
	rows := []int{}
	for _, s := range spans {
		from, to := e.between(s.from, s.to)
		rows = append(rows, e.saying(claim, from, to)...)
	}
	return mark, rows
}

// between returns the rows from one time to another, at least the one nearest to them. A
// row belongs to the second it begins in, whichever row ends in that second.
func (e *Evidence) between(from, to int) (int, int) {
	first := 0
	for first+1 < len(e.rows) && (intOf(e.rows[first]["end_ms"])/1000 < from || intOf(e.rows[first+1]["start_ms"])/1000 <= from) {
		first++
	}
	last := first
	for last+1 < len(e.rows) && intOf(e.rows[last+1]["start_ms"])/1000 < to {
		last++
	}
	return first, last
}

// saying picks the lines of a passage that say most of a claim, three at most.
func (e *Evidence) saying(claim []string, first, last int) []int {
	score := map[int]float64{}
	for _, term := range claim {
		for _, row := range e.found[term] {
			if first <= row && row <= last {
				score[row] += e.weight[term]
			}
		}
	}
	rows := []int{first}
	for row := first; row <= last; row++ {
		if score[row] > 0 {
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b int) int { return cmp.Compare(score[b], score[a]) })
	most := score[rows[0]]
	rows = slices.DeleteFunc(rows, func(row int) bool { return score[row] < most/2 })
	rows = rows[:min(len(rows), 3)]
	slices.Sort(rows)
	return slices.Compact(rows)
}

// share is how much of a claim is said at some times.
func (e *Evidence) share(claim []string, during func(from, to int) bool) float64 {
	held, whole := 0.0, 1e-9
	for _, term := range claim {
		whole += e.weight[term]
		if slices.ContainsFunc(e.found[term], func(row int) bool {
			return during(intOf(e.rows[row]["start_ms"])/1000, intOf(e.rows[row]["end_ms"])/1000)
		}) {
			held += e.weight[term]
		}
	}
	return held / whole
}

// passage finds the rows within so many seconds that hold the most of a claim.
func (e *Evidence) passage(claim []string, seconds int) (first, last int, share float64) {
	type hit struct{ row, term int }
	hits, whole := []hit{}, 1e-9
	for k, term := range claim {
		whole += e.weight[term]
		for _, row := range e.found[term] {
			hits = append(hits, hit{row, k})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.term, b.term)) })
	count, held, right := make([]int, len(claim)), 0.0, 0
	for left, hit := range hits {
		for right < len(hits) && (hits[right].row == hit.row ||
			intOf(e.rows[hits[right].row]["end_ms"])-intOf(e.rows[hit.row]["start_ms"]) <= seconds*1000) {
			if count[hits[right].term]++; count[hits[right].term] == 1 {
				held += e.weight[claim[hits[right].term]]
			}
			right++
		}
		if held/whole > share+1e-9 && (left == 0 || hits[left-1].row != hit.row) {
			first, last, share = hit.row, hits[right-1].row, held/whole
		}
		if count[hit.term]--; count[hit.term] == 0 {
			held -= e.weight[claim[hit.term]]
		}
	}
	return first, last, share
}
