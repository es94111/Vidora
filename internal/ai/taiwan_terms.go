package ai

import (
	_ "embed"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/textlayout"
)

// The CSV is compiled into the server. Aliases are lookup keys only; an
// occurrence is never a license to replace text in a transcript.
//
// The evidence column states why a row may reach a prompt:
//
//	safe    the word has one established sense
//	domain  a cue of the row or of its field is anywhere in the context
//	nearby  one of the row's own cues is close to the word
//	topic   no term: the cues that show a text is about this field
//
// A cue never contains the target, or a wrong translation would confirm
// itself when a finished draft is checked. The not column lists phrases that
// contain the word but mean something else, for every row of that word. The
// case column is "exact" for names that are ordinary words in other spellings.
// Chinese aliases need no evidence, so each must mean the target in any text.
//
//go:embed taiwan_terms.csv
var taiwanCSV string

type taiwanTerm struct {
	domain, source, target, evidence string
	// names are the Latin spellings of the word, as written in the table.
	names, cues []string
	exact       bool
}

// A key without terms is a phrase that hides the words inside it.
type taiwanIndex struct {
	keys  map[rune][]string
	terms map[string][]taiwanTerm
}

var taiwanUsage = mustLoadTaiwanUsage(taiwanCSV)

func plainText(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "’", "'")
}

func termKey(s string) string {
	return strings.ToLower(plainText(s))
}

func mustLoadTaiwanUsage(table string) taiwanIndex {
	index, err := loadTaiwanUsage(table)
	if err != nil {
		panic(err)
	}
	return index
}

const taiwanColumns = "domain,source,target,tgt_lng,aliases,evidence,cues,not,case"

func loadTaiwanUsage(table string) (taiwanIndex, error) {
	index := taiwanIndex{map[rune][]string{}, map[string][]taiwanTerm{}}
	topics := map[string][]string{}
	reader := csv.NewReader(strings.NewReader(table))
	header, err := reader.Read()
	if err != nil || strings.Join(header, ",") != taiwanColumns {
		return index, errors.New("taiwan_terms.csv line 1: the columns must be " + taiwanColumns)
	}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err == nil {
			err = index.addRow(row, topics)
		}
		if err != nil {
			line, _ := reader.FieldPos(0)
			return index, fmt.Errorf("taiwan_terms.csv line %d: %w", line, err)
		}
	}
	for _, keys := range index.keys {
		slices.SortStableFunc(keys, func(a, b string) int { return len(b) - len(a) })
	}
	return index, nil
}

func (index taiwanIndex) addRow(row []string, topics map[string][]string) error {
	domain, source, target, language, evidence := row[0], row[1], row[2], row[3], row[5]
	var lists [3][]string
	for i, cell := range []string{row[4], row[6], row[7]} {
		if cell == "" {
			continue
		}
		lists[i] = strings.Split(cell, "|")
		seen := map[string]bool{}
		for _, item := range lists[i] {
			if key := termKey(item); key == "" || seen[key] || (i > 0 && key != item) {
				return fmt.Errorf("%q in a list is empty, repeated or not in plain lower case", item)
			}
			seen[termKey(item)] = true
		}
	}
	aliases, cues, blocked := lists[0], lists[1], lists[2]

	if evidence == "topic" {
		if domain == "" || topics[domain] != nil || len(cues) == 0 || strings.Join(row[1:5], "")+row[7]+row[8] != "" {
			return errors.New("a topic row has a new domain, cues and nothing else")
		}
		topics[domain] = cues
		return nil
	}
	var topic []string
	for _, name := range strings.Split(domain, "、") {
		if topics[name] == nil {
			return fmt.Errorf("domain %q has no topic row above", name)
		}
		topic = append(topic, topics[name]...)
	}
	if source == "" || source != plainText(source) {
		return fmt.Errorf("source %q is empty or has stray spaces", source)
	}
	if (target == "") != (language == "auto") || (target != "" && language != "zh-TW") {
		return errors.New("tgt_lng is auto without a target and zh-TW with one")
	}
	if row[8] != "" && row[8] != "exact" {
		return fmt.Errorf("unknown case %q", row[8])
	}
	if (evidence == "safe" && len(cues) > 0) || (evidence == "nearby" && len(cues) == 0) {
		return errors.New("a nearby row needs cues and a safe row has none")
	}

	term := taiwanTerm{domain: domain, source: source, target: target, evidence: evidence, exact: row[8] == "exact"}
	for _, name := range append([]string{source}, aliases...) {
		if name[0] < utf8.RuneSelf {
			term.names = append(term.names, name)
		}
	}
	inName := func(phrase string) bool {
		return slices.ContainsFunc(term.names, func(name string) bool { return containsDomainCue(termKey(name), phrase) })
	}
	selfProof := func(cue string) bool {
		return inName(cue) || (target != "" && strings.Contains(cue, termKey(target)))
	}
	if i := slices.IndexFunc(cues, selfProof); i >= 0 {
		return fmt.Errorf("cue %q is part of the term or repeats its target", cues[i])
	}
	switch evidence {
	case "safe":
	case "nearby":
		term.cues = cues
	case "domain":
		term.cues = append(slices.Clone(cues), slices.DeleteFunc(slices.Clone(topic), selfProof)...)
	default:
		return fmt.Errorf("evidence %q is not safe, domain or nearby", evidence)
	}

	added := map[string]bool{}
	for _, name := range append([]string{source, target}, aliases...) {
		key := termKey(name)
		if key == "" || added[key] {
			continue
		}
		added[key] = true
		known, exists := index.terms[key]
		if exists && len(known) == 0 {
			return fmt.Errorf("%q is a blocked phrase of another row", name)
		}
		for _, other := range known {
			shared := slices.ContainsFunc(term.cues, func(cue string) bool { return slices.Contains(other.cues, cue) })
			if other.target != target && (key[0] >= utf8.RuneSelf || evidence == "safe" || other.evidence == "safe" || shared) {
				return fmt.Errorf("nothing tells %q apart from its sense in %s", name, other.domain)
			}
		}
		index.add(key, append(known, term))
	}
	for _, phrase := range blocked {
		if inName(phrase) || !slices.ContainsFunc(term.names, func(name string) bool { return containsDomainCue(phrase, termKey(name)) }) {
			return fmt.Errorf("blocked phrase %q does not contain the term", phrase)
		}
		if len(index.terms[phrase]) > 0 {
			return fmt.Errorf("blocked phrase %q is a term itself", phrase)
		}
		index.add(phrase, nil)
	}
	return nil
}

func (index taiwanIndex) add(key string, terms []taiwanTerm) {
	if _, exists := index.terms[key]; !exists {
		first, _ := utf8.DecodeRuneInString(key)
		index.keys[first] = append(index.keys[first], key)
	}
	index.terms[key] = terms
}

func latinPart(r rune) bool {
	return unicode.Is(unicode.Latin, r) || unicode.IsDigit(r) || r == '_'
}

// Match the longest phrase at each position (Supreme Court before Court,
// of course before Course). Chinese and Latin text may touch.
func (index taiwanIndex) matches(text string, visit func(string, []taiwanTerm)) {
	written := plainText(text)
	text = strings.ToLower(written)
	if len(written) != len(text) {
		// A rare letter changed its length, so positions no longer agree.
		written = text
	}
	for pos := 0; pos < len(text); {
		first, width := utf8.DecodeRuneInString(text[pos:])
		prev, _ := utf8.DecodeLastRuneInString(text[:pos])
		if !latinPart(first) || !latinPart(prev) {
			for _, key := range index.keys[first] {
				if !strings.HasPrefix(text[pos:], key) {
					continue
				}
				last, _ := utf8.DecodeLastRuneInString(key)
				next, _ := utf8.DecodeRuneInString(text[pos+len(key):])
				if latinPart(last) && latinPart(next) {
					continue
				}
				width = len(key)
				spelling := written[pos : pos+width]
				terms := slices.DeleteFunc(slices.Clone(index.terms[key]), func(term taiwanTerm) bool {
					return term.exact && key[0] < utf8.RuneSelf && !slices.Contains(term.names, spelling)
				})
				if len(terms) > 0 {
					visit(key, terms)
				}
				break
			}
		}
		pos += width
	}
}

func containsDomainCue(text, cue string) bool {
	for {
		before, after, found := strings.Cut(text, cue)
		if !found {
			return false
		}
		if cue[0] >= utf8.RuneSelf {
			return true
		}
		left, _ := utf8.DecodeLastRuneInString(before)
		right, _ := utf8.DecodeRuneInString(after)
		if !latinPart(left) && !latinPart(right) {
			return true
		}
		text = after
	}
}

// Cues are nouns or fixed phrases, so a plural counts as well.
func containsAnyCue(text string, cues []string) bool {
	return slices.ContainsFunc(cues, func(cue string) bool {
		return containsDomainCue(text, cue) || containsDomainCue(text, cue+"s")
	})
}

const maxTaiwanHints = 32

// nearbyReach is about three subtitles on each side. It counts bytes because
// a Chinese character says as much as a few Latin letters.
const nearbyReach = 250

func (index taiwanIndex) ambiguous(source string) bool {
	return len(index.terms[termKey(source)]) > 1
}

// taiwanHints offers a term only with the evidence its row asks for, and
// nothing when two senses remain possible: models follow a wrong hint.
// Per-video spellings, corrections and translations take precedence.
// Nearby speech can identify the subject, but contributes no glossary entries.
func taiwanHints(texts []string, nearby string, custom ...[]GlossaryTerm) string {
	protected := map[string]bool{}
	for _, terms := range custom {
		for _, term := range terms {
			if strings.TrimSpace(term.Source) != "" && strings.TrimSpace(term.Target) != "" {
				protected[termKey(term.Source)] = true
			}
		}
	}
	context := termKey(nearby)
	starts := make([]int, len(texts))
	for i, text := range texts {
		starts[i] = len(context) + 1
		context += " " + termKey(text)
	}
	targets := map[string]string{}
	unclear := map[string]bool{}
	type hint struct{ source, line string }
	hints := []hint{}
	for i, text := range texts {
		end := starts[i] + len(termKey(text))
		around := context[max(0, starts[i]-nearbyReach):min(len(context), end+nearbyReach)]
		taiwanUsage.matches(text, func(key string, terms []taiwanTerm) {
			if protected[key] {
				return
			}
			for _, term := range terms {
				source, target := termKey(term.source), termKey(term.target)
				// Already-correct Chinese needs no reverse English gloss.
				if (key == target && key != source) || protected[source] || protected[target] {
					continue
				}
				if key[0] < utf8.RuneSelf &&
					(term.evidence == "domain" && !containsAnyCue(context, term.cues) ||
						term.evidence == "nearby" && !containsAnyCue(around, term.cues)) {
					continue
				}
				if known, exists := targets[source]; exists {
					unclear[source] = unclear[source] || known != term.target
					continue
				}
				targets[source] = term.target
				line := "[" + term.domain + "] " + term.source
				if term.target == "" {
					line += "（保留原文拼法）"
				} else {
					if key != source {
						line += "（" + key + "）"
					}
					line += " → " + term.target
				}
				hints = append(hints, hint{source, line})
			}
		})
	}
	hints = slices.DeleteFunc(hints, func(h hint) bool { return unclear[h.source] })
	if len(hints) == 0 {
		return ""
	}
	lines := ""
	for _, h := range hints[:min(len(hints), maxTaiwanHints)] {
		lines += h.line + "\n"
	}
	return "台灣用詞參考（依語境選用，影片自訂詞庫優先）\n" +
		"只在方括號所示領域且詞義相符時採用。一般用法、不同詞義及人名不可套用。保留原文的名稱請維持大小寫。不要把參考表抄進字幕。\n" +
		lines
}

func promptTexts(items []orderedObject) []string {
	texts := make([]string, 0, len(items))
	for _, item := range items {
		for _, field := range item {
			if field.key == "text" || field.key == "source" {
				texts = append(texts, textOf(field.value))
			}
		}
	}
	return texts
}

// With automatic detection the job may have no language label. Only apply
// Chinese guidance to Han text, excluding kana and Hangul.
func autoChinese(language string, texts []string) bool {
	lang := strings.ToLower(strings.TrimSpace(language))
	if lang != "" && lang != "auto" && !strings.HasPrefix(lang, "未指定") {
		return false
	}
	return textlayout.LooksChinese(strings.Join(texts, " "))
}
