package corrections

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// A person writes a dictionary one entry a line, the wrong words first:
//
//	王小名,王曉名 > 王曉明
//
// Commas may be full-width, and → is as good as >. Words that contain one of these marks
// stand in quotation marks. In the dictionary for the proofreading a line may also name
// right words alone, which the AI has to leave as they are.

// Entry is one right word with everything that is written for it by mistake.
type Entry struct {
	Right string   `json:"right"`
	Wrong []string `json:"wrong"`
}

// Problem is a line nobody can read.
type Problem struct {
	Line   int    `json:"line"`
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

// ParseDictionary reads the lines. With alone, a line without an arrow lists right words.
func ParseDictionary(text string, alone bool) ([]Rule, []Problem) {
	rules, problems, targets := []Rule{}, []Problem{}, map[string]string{}
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		wrong, right, reason := parseLine(line, alone)
		found := []Rule{}
		for _, word := range wrong {
			target := right
			if right == "" { // right words alone
				target = word
			}
			switch earlier, known := targets[word]; {
			case reason != "":
			case FieldLength(word) > MaxFieldLength || FieldLength(target) > MaxFieldLength:
				reason = fmt.Sprintf("「%s…」太長，每個文字最多 %d 個字元。", head(word, 20), MaxFieldLength)
			case word == target && !alone:
				reason = fmt.Sprintf("「%s」左右相同。", word)
			case known && earlier != target:
				reason = fmt.Sprintf("「%s」有兩個不同的正確文字：「%s」和「%s」。", word, earlier, target)
			case !known:
				targets[word], found = target, append(found, Rule{Source: word, Target: target})
			}
		}
		if reason != "" {
			problems = append(problems, Problem{Line: i + 1, Text: line, Reason: reason})
			continue
		}
		rules = append(rules, found...)
	}
	return rules, problems
}

// parseLine splits a line into its words. right is empty for right words alone.
func parseLine(line string, alone bool) (wrong []string, right, reason string) {
	sides, word, quoted := [][]string{{}}, strings.Builder{}, false
	next := func() {
		if text := Trim(word.String()); text != "" {
			sides[len(sides)-1] = append(sides[len(sides)-1], text)
		}
		word.Reset()
	}
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		switch r := runes[i]; {
		case quoted && strings.ContainsRune("\"“”", r) && i+1 < len(runes) && runes[i+1] == r:
			word.WriteRune(r)
			i++
		case strings.ContainsRune("\"“”", r):
			quoted = !quoted
		case quoted:
			word.WriteRune(r)
		case strings.ContainsRune(",，、", r):
			next()
		case strings.ContainsRune(">＞→⇒", r), strings.ContainsRune("-=", r) && i+1 < len(runes) && runes[i+1] == '>':
			if r == '-' || r == '=' {
				i++
			}
			next()
			sides = append(sides, []string{})
		default:
			word.WriteRune(r)
		}
	}
	next()
	switch {
	case quoted:
		return nil, "", "引號沒有成對。"
	case len(sides) == 1 && alone:
		return sides[0], "", ""
	case len(sides) == 1:
		return nil, "", "少了「>」，請寫成「錯誤文字 > 正確文字」。"
	case len(sides) > 2:
		return nil, "", "一行只能有一個「>」。文字裡本來就有的話，請用引號括起來。"
	case len(sides[1]) == 0:
		return nil, "", "「>」右邊要有正確文字。"
	case len(sides[1]) > 1:
		return nil, "", "「>」右邊只能有一個正確文字。文字裡本來就有逗號的話，請用引號括起來。"
	case len(sides[0]) == 0:
		return nil, "", "「>」左邊要有錯誤文字。"
	}
	return sides[0], sides[1][0], ""
}

// Entries gathers the rules by their right word, sorted.
func Entries(rules []Rule) []Entry {
	entries, at := []Entry{}, map[string]int{}
	for _, rule := range rules {
		i, known := at[rule.Target]
		if !known {
			i, at[rule.Target] = len(entries), len(entries)
			entries = append(entries, Entry{Right: rule.Target, Wrong: []string{}})
		}
		if rule.Source != rule.Target {
			entries[i].Wrong = append(entries[i].Wrong, rule.Source)
		}
	}
	for _, entry := range entries {
		slices.Sort(entry.Wrong)
	}
	slices.SortFunc(entries, func(a, b Entry) int { return cmp.Compare(a.Right, b.Right) })
	return entries
}

// FormatDictionary writes entries the way ParseDictionary reads them.
func FormatDictionary(entries []Entry) string {
	lines := make([]string, len(entries))
	for i, entry := range entries {
		wrong := make([]string, len(entry.Wrong))
		for k, word := range entry.Wrong {
			wrong[k] = quote(word)
		}
		lines[i] = quote(entry.Right)
		if len(wrong) > 0 {
			lines[i] = strings.Join(wrong, ",") + " > " + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

func quote(word string) string {
	if strings.ContainsAny(word, ",，、>＞→⇒\"“”") {
		word = strings.NewReplacer("\"", "\"\"", "“", "““", "”", "””").Replace(word)
		return `"` + word + `"`
	}
	return word
}
