package ai

import (
	_ "embed"
	"encoding/csv"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/textlayout"
)

// The CSV is compiled into the server. Aliases are lookup keys only; an
// occurrence is never a license to replace text in a transcript.
//
//go:embed taiwan_terms.csv
var taiwanCSV string

type taiwanTerm struct {
	domain, source, target string
}

type taiwanIndex struct {
	keys  map[rune][]string
	terms map[string][]taiwanTerm
}

var taiwanUsage = loadTaiwanUsage()

func termKey(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "’", "'"))
}

func loadTaiwanUsage() taiwanIndex {
	rows, err := csv.NewReader(strings.NewReader(taiwanCSV)).ReadAll()
	if err != nil {
		panic(err)
	}
	index := taiwanIndex{map[rune][]string{}, map[string][]taiwanTerm{}}
	for _, row := range rows[1:] {
		added := map[string]bool{}
		term := taiwanTerm{row[0], row[1], row[2]}
		if (term.target == "" && row[3] != "auto") || (term.target != "" && row[3] != "zh-TW") {
			panic("invalid Taiwan glossary language: " + term.source)
		}
		for _, name := range append([]string{term.source, term.target}, strings.Split(row[4], "|")...) {
			key := termKey(name)
			if key == "" || added[key] {
				continue
			}
			added[key] = true
			if len(index.terms[key]) == 0 {
				first, _ := utf8.DecodeRuneInString(key)
				index.keys[first] = append(index.keys[first], key)
			}
			index.terms[key] = append(index.terms[key], term)
		}
	}
	for _, keys := range index.keys {
		slices.SortStableFunc(keys, func(a, b string) int { return len(b) - len(a) })
	}
	return index
}

func latinPart(r rune) bool {
	return unicode.Is(unicode.Latin, r) || unicode.IsDigit(r) || r == '_'
}

// Match the longest phrase at each position (Supreme Court before Court,
// Machine Learning before Learning). Chinese and Latin text may touch.
func (index taiwanIndex) matches(text string, visit func(string, []taiwanTerm)) {
	text = termKey(text)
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
				visit(key, index.terms[key])
				width = len(key)
				break
			}
		}
		pos += width
	}
}

// Common words need positive evidence before suggesting a specialist sense.
// In particular, "code generation" in a lecture is not a legal code, and
// "raw data" has nothing to do with camera files.
var domainCues = map[string][]string{
	"程式設計":   {"程式設計", "程式碼", "軟體", "測試", "編譯", "程式庫", "software", "developer", "repository", "code review", "pull request", "runtime", "unit tests", "compiler", "github", "lint", "programming", "codebase", "verification artifacts", "formal verification"},
	"新聞媒體":   {"新聞媒體", "新聞", "記者", "事實查核", "報導", "journalism", "newsroom", "journalist", "fact-checking", "reporter"},
	"法律":     {"法律", "刑法", "民法", "法條", "法条", "法院", "律師", "律师", "遺囑", "遗嘱", "刑事", "legal", "court", "statute", "penal", "lawyer", "testament", "probate", "civil law"},
	"網球":     {"網球", "网球", "發球", "发球", "球場", "球场", "破發", "tennis", "racket", "serve", "deuce", "tiebreak", "match point"},
	"程式設計競賽": {"程式設計競賽", "競程", "编程竞赛", "程式競賽", "題解", "题解", "評測", "评测", "測資", "测试用例", "icpc", "competitive programming", "programming competition", "test case", "online judge", "codeforces", "leetcode"},
	"攝影":     {"攝影", "摄影", "相機", "相机", "鏡頭", "镜头", "光圈", "快門", "快门", "拍照", "camera", "lens", "photography", "jpeg", "aperture"},
	"體育":     {"體育", "体育", "比賽", "比赛", "球員", "球员", "球隊", "球队", "sports", "athlete", "rugby", "football", "baseball", "hockey"},
}

func needsDomain(source string) bool {
	switch source {
	case "Verification", "Will", "Code", "Order", "Trust", "Battery", "Trial", "Let", "Set", "Return", "Love", "Net", "Pressure", "Court", "Task", "sample", "generator", "Penalty", "practice", "Official", "Citation", "RAW", "Body", "Balance", "Angle", "Focus", "Depth", "Prime", "Street", "Base", "Try", "Goal", "Stick", "Track", "Conversion":
		return true
	}
	return false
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

func domainApplies(term taiwanTerm, context string) bool {
	var cues []string
	switch {
	case term.source == "Paper":
		cues = []string{"文具", "紙張", "纸张", "紙本", "纸本", "白紙", "白纸", "鉛筆", "铅笔", "pen and paper", "sheet of paper", "stationery", "pencil", "paper size"}
	case needsDomain(term.source):
		cues = domainCues[term.domain]
	default:
		return true
	}
	for _, cue := range cues {
		if containsDomainCue(context, cue) {
			return true
		}
	}
	return false
}

const maxTaiwanHints = 32

func (index taiwanIndex) ambiguous(source string) bool {
	return len(index.terms[termKey(source)]) > 1
}

// Keep ambiguous senses together. Per-video spellings, corrections and
// translations take precedence over every built-in candidate.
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
	context := termKey(nearby + " " + strings.Join(texts, " "))
	seen := map[taiwanTerm]bool{}
	lines := []string{}
	for _, text := range texts {
		taiwanUsage.matches(text, func(key string, terms []taiwanTerm) {
			if protected[key] || len(lines)+len(terms) > maxTaiwanHints {
				return
			}
			for _, term := range terms {
				// Already-correct Chinese needs no reverse English gloss.
				source, target := termKey(term.source), termKey(term.target)
				if (key == target && key != source) || seen[term] || protected[source] || protected[target] || !domainApplies(term, context) {
					continue
				}
				seen[term] = true
				line := "[" + term.domain + "] " + term.source
				if term.target == "" {
					line += "（保留原文拼法）"
				} else {
					if key != source {
						line += "（" + key + "）"
					}
					line += " → " + term.target
				}
				lines = append(lines, line)
			}
		})
		if len(lines) == maxTaiwanHints {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "台灣用詞參考（依語境選用，影片自訂詞庫優先）\n" +
		"只在方括號所示領域且詞義相符時採用。一般用法、不同詞義及人名不可套用。保留原文的名稱請維持大小寫。不要把參考表抄進字幕。\n" +
		strings.Join(lines, "\n") + "\n"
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
