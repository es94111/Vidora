// Package ai ports the Ask AI text handling: the one-request context budget,
// transcript retrieval, follow-up question normalisation, model reply parsing
// and the provider clients.
package ai

import (
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Roughly four characters per token for Chinese and English prose, which is
// close enough to keep a request inside a provider's window without pretending
// to be an exact tokenizer.
const CharsPerToken = 4

// FallbackBudgetTokens is the cap a rebuilt request takes after the model
// refuses an unbounded one for exceeding its context window.
const FallbackBudgetTokens = 8000

// ReservedOutputTokens keeps room for the answer itself; the context may never
// take the whole window.
const ReservedOutputTokens = 1500

// MinUsefulTokens is the smallest shortened part worth reading; anything
// shorter is left out whole instead of cut to a stub.
const MinUsefulTokens = 200

// KeepOrder is the order parts are kept in. Web results are the least tied to
// this video, so they are given up first; the conversation history outranks
// the summary because follow-up questions depend on it.
var KeepOrder = []string{"cues", "transcript", "history", "summary", "web"}

// PartOrder is the order parts are given up in, the reverse of KeepOrder.
var PartOrder = reversed(KeepOrder)

// PartLabels are the reader-facing names used by Report.
var PartLabels = map[string]string{
	"web":        "網路搜尋結果",
	"history":    "先前的對話",
	"summary":    "影片摘要",
	"transcript": "整部逐字稿",
	"cues":       "字幕片段",
}

// BudgetEnv names the environment variable that overrides the budget.
const BudgetEnv = "VIDORA_ASK_BUDGET_TOKENS"

// EstimateTokens is the likely token count of a piece of text.
func EstimateTokens(text string) int {
	return tokensForChars(utf8.RuneCountInString(text))
}

func tokensForChars(length int) int { return (length + CharsPerToken - 1) / CharsPerToken }

// BudgetTokens reads the token budget of one request from the environment.
// Zero means no cap: every part travels whole, and a model that refuses the
// request for length gets one shorter rebuilt attempt instead. A cap below
// ReservedOutputTokens + 500 is raised to that floor.
func BudgetTokens(total *int) int {
	value := 0
	if total != nil {
		value = *total
	} else if raw := strings.TrimSpace(os.Getenv(BudgetEnv)); digits(raw) {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			value = parsed
		}
	}
	if value <= 0 {
		return 0
	}
	floor := ReservedOutputTokens + 500
	if value < floor {
		return floor
	}
	return value
}

// DroppedPart is one part that did not fit, and why.
type DroppedPart struct {
	Part   string `json:"part"`
	Reason string `json:"reason"`
}

// Budget is the shared allowance of one request. Total and ContextLimit report
// 0 when the allowance is unbounded.
type Budget struct {
	Total         int
	ContextLimit  int
	Unlimited     bool
	parts         map[string]budgetPart
	kept          map[string]string
	Dropped       []DroppedPart
	partOrderSeen []string
	fixedTokens   int
}

type budgetPart struct {
	text      string
	tokens    int
	required  bool
	runeWidth func(rune) int
}

func (p budgetPart) estimate(text string) int {
	if p.runeWidth == nil {
		return EstimateTokens(text)
	}
	chars := 0
	for _, r := range text {
		chars += p.runeWidth(r)
	}
	return tokensForChars(chars)
}

func (p budgetPart) prefix(charLimit int) string {
	if charLimit <= 0 {
		return ""
	}
	if p.runeWidth == nil {
		return headRunes(p.text, charLimit)
	}
	for index, r := range p.text {
		charLimit -= p.runeWidth(r)
		if charLimit < 0 {
			return p.text[:index]
		}
	}
	return p.text
}

// NewBudget builds the allowance of one request. A zero total is unbounded and
// keeps every part whole.
func NewBudget(total *int) *Budget {
	value := BudgetTokens(total)
	limit := value - ReservedOutputTokens
	if limit < 0 {
		limit = 0
	}
	return &Budget{Total: value, ContextLimit: limit, Unlimited: value == 0,
		parts: map[string]budgetPart{}, kept: map[string]string{}}
}

// Add puts one part into the budget, replacing an earlier text of that name.
func (b *Budget) Add(name, text string, required bool) *Budget {
	return b.AddEncoded(name, text, required, nil)
}

// AddEncoded sizes text as it will be sent, keeping truncation on source-rune
// boundaries. runeWidth returns the character count of one encoded rune.
func (b *Budget) AddEncoded(name, text string, required bool, runeWidth func(rune) int) *Budget {
	if _, present := b.parts[name]; !present {
		b.partOrderSeen = append(b.partOrderSeen, name)
	}
	part := budgetPart{text: text, required: required, runeWidth: runeWidth}
	part.tokens = part.estimate(text)
	b.parts[name] = part
	return b
}

// ReserveContext accounts for fixed framing around the variable parts.
func (b *Budget) ReserveContext(tokens int) { b.fixedTokens += tokens }

// FitsAfterRequired reports whether optional framing fits without trimming
// any required part. It is checked after adding the parts and before allocation.
func (b *Budget) FitsAfterRequired(tokens int) bool {
	if b.Unlimited {
		return true
	}
	room := b.ContextLimit - b.fixedTokens - tokens
	for _, part := range b.parts {
		if part.required {
			room -= part.tokens
		}
	}
	return room >= 0
}

// Allocate fits the parts into the budget and reports what was left out.
//
// An unbounded budget keeps every part whole. Otherwise required parts are
// always kept and trimmed only when they alone are larger than the whole
// request. Optional parts are kept in KeepOrder: one that fits whole is kept,
// one that is too large is shortened to what is left, and one with no room at
// all is left out.
func (b *Budget) Allocate() map[string]string {
	b.kept = map[string]string{}
	b.Dropped = []DroppedPart{}
	if b.Unlimited {
		for _, name := range b.partOrderSeen {
			part := b.parts[name]
			if !part.required && part.text == "" {
				continue
			}
			b.kept[name] = part.text
		}
		return b.kept
	}
	room := max(0, b.ContextLimit-b.fixedTokens)
	for _, name := range b.partOrderSeen {
		part := b.parts[name]
		if !part.required {
			continue
		}
		if part.tokens <= room {
			b.kept[name] = part.text
			room -= part.tokens
			continue
		}
		reason := "omitted"
		if prefix := part.prefix(room * CharsPerToken); prefix != "" {
			b.kept[name] = prefix
			reason = "shortened"
		}
		b.Dropped = append(b.Dropped, DroppedPart{Part: name, Reason: reason})
		room = 0
	}
	for _, name := range KeepOrder {
		part, present := b.parts[name]
		if !present || part.required || part.text == "" {
			continue
		}
		if room <= 0 {
			b.Dropped = append(b.Dropped, DroppedPart{Part: name, Reason: "omitted"})
			continue
		}
		if part.tokens <= room {
			b.kept[name] = part.text
			room -= part.tokens
			continue
		}
		if room >= MinUsefulTokens {
			b.kept[name] = part.prefix(room * CharsPerToken)
			room = 0
			b.Dropped = append(b.Dropped, DroppedPart{Part: name, Reason: "shortened"})
		} else {
			b.Dropped = append(b.Dropped, DroppedPart{Part: name, Reason: "omitted"})
		}
	}
	b.sortDropped()
	return b.kept
}

// Report is the readable line about what did not fit into the request.
func (b *Budget) Report() string {
	if len(b.Dropped) == 0 {
		return ""
	}
	parts := make([]string, 0, len(b.Dropped))
	for _, item := range b.Dropped {
		label, known := PartLabels[item.Part]
		if !known {
			label = item.Part
		}
		reason := "略過"
		if item.Reason == "shortened" {
			reason = "縮短"
		}
		parts = append(parts, label+"（"+reason+"）")
	}
	return "這次送出的內容超過長度上限，" + strings.Join(parts, "、") + "已被縮短或略過。"
}

// UsedTokens is how much of the budget the kept parts take.
func (b *Budget) UsedTokens() int {
	total := b.fixedTokens
	for name, text := range b.kept {
		total += b.parts[name].estimate(text)
	}
	return total
}

// Kept is the text that survived Allocate.
func (b *Budget) Kept(name string) string { return b.kept[name] }

func (b *Budget) sortDropped() {
	rank := func(name string) int {
		for index, part := range PartOrder {
			if part == name {
				return index
			}
		}
		return -1
	}
	ordered := make([]DroppedPart, len(b.Dropped))
	copy(ordered, b.Dropped)
	// Python's sort is stable and unknown names rank 0, so they stay in front.
	insertionSort(ordered, func(left, right DroppedPart) bool {
		leftRank, rightRank := rank(left.Part), rank(right.Part)
		if leftRank < 0 {
			leftRank = 0
		}
		if rightRank < 0 {
			rightRank = 0
		}
		return leftRank < rightRank
	})
	b.Dropped = ordered
}

func insertionSort(items []DroppedPart, less func(left, right DroppedPart) bool) {
	for index := 1; index < len(items); index++ {
		for current := index; current > 0 && less(items[current], items[current-1]); current-- {
			items[current], items[current-1] = items[current-1], items[current]
		}
	}
}

func reversed(values []string) []string {
	out := make([]string, 0, len(values))
	for index := len(values) - 1; index >= 0; index-- {
		out = append(out, values[index])
	}
	return out
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func headRunes(value string, limit int) string {
	runes := []rune(value)
	if limit >= len(runes) {
		return value
	}
	if limit < 0 {
		return ""
	}
	return string(runes[:limit])
}
