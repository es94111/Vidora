package ai

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func reading(id int64, voted string, heard ...string) VoteReading {
	r := VoteReading{ID: id, Voted: voted}
	for i, text := range heard {
		r.Heard = append(r.Heard, VoteHeard{Model: []string{"mlx-community/cohere-x", "mlx-local/qwen3", "mlx-local/blackbear-asr"}[i], Text: text})
	}
	return r
}

func TestOnlySentencesHeardDifferentlyAreRead(t *testing.T) {
	for name, c := range map[string]struct {
		reading VoteReading
		want    bool
	}{
		"marks, script and case": {reading(1, "我用 Mac，寫。", "我用 Mac，寫。", "我用mac写", "我用 MAC 寫"), false},
		"another word":           {reading(1, "待了三年", "代了三年", "待了三年", "待了三年"), true},
		"a model failed":         {reading(1, "代了三年", "代了三年", "待了三年", ""), false},
		"an older Mac":           {reading(1, "代了三年", "代了三年"), false},
	} {
		if got := c.reading.Disputed(); got != c.want {
			t.Errorf("%s: disputed = %v", name, got)
		}
	}
}

func TestVoteReaderMessagesShowAllThreeTextsAndTheContext(t *testing.T) {
	all := []VoteReading{reading(7, strings.Repeat("前", 200)+"句"), reading(8, "打开 cloud code", "打开 cloud code", "打開 cloud", "打开 Claude Code"), reading(9, "後句"+strings.Repeat("後", 200))}
	messages := VoteReaderMessages("自己寫的規則", "Claude Code", "示範影片", all, []int{1})
	system, user := messages[0].Content.(string), messages[1].Content.(string)
	if !strings.HasPrefix(system, "自己寫的規則\n") || !strings.HasSuffix(system, VoteReaderFormat) || !strings.Contains(system, "JSON") {
		t.Errorf("system = %q", system)
	}
	for _, want := range []string{"影片：示範影片\n", "可能出現的詞：Claude Code\n", "第 1 句\n", "Cohere：打開 cloud code\n", "Qwen：打開 cloud\n", "黑熊：打開 Claude Code\n",
		"投票稿：打開 cloud code\n", "前文：" + strings.Repeat("前", 119) + "句\n", "後文：後句" + strings.Repeat("後", 78) + "\n"} {
		if !strings.Contains(user, want) {
			t.Errorf("missing %q in %q", want, user)
		}
	}
}

func TestReadVotesAppliesOnlyClearEdits(t *testing.T) {
	all := []VoteReading{reading(1, "不問這句"), reading(4, "他代了三年三年"), reading(5, "我用 cloud code 写")}
	got, err := ReadVotes("```json\n"+`{"sentences":[{"n":1,"edits":[{"old":"代了","new":"待了"},{"old":"三年","new":"五年"},{"old":"沒有","new":"有"},{"old":"","new":"多"}]},
		{"n":2,"edits":[{"old":"cloud code","new":"Claude Code"}]}]}`+"\n```", all, []int{1, 2})
	if want := (VoteAnswer{Read: 2, Changed: map[int64]string{4: "他待了三年三年", 5: "我用 Claude Code 寫"}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("read = %v (%v), want %v", got, err, want)
	}
	for _, wrong := range []string{"好的", `{"sentences":[]}`, `{"sentences":[{"n":3,"edits":[]}]}`, `{"sentences":[{"n":1,"edits":[]},{"n":1,"edits":[]}]}`} {
		if _, err := ReadVotes(wrong, all, []int{1, 2}); !errors.Is(err, ErrVoteReply) {
			t.Errorf("%s: %v", wrong, err)
		}
	}
	// A script of its own is no reason to rewrite a sentence.
	if got, err := ReadVotes(`{"sentences":[{"n":1,"edits":[]}]}`, all, []int{2}); err != nil || got.Read != 1 || len(got.Changed) != 0 {
		t.Errorf("unchanged = %v, %v", got, err)
	}
	if got, err := ReadVotes(`{"sentences":[{"n":2,"edits":[]}]}`, all, []int{1, 2}); err != nil || got.Read != 1 {
		t.Errorf("a sentence left out = %v, %v", got, err)
	}
}

func TestEditsKeepToTheSentenceThatWasAsked(t *testing.T) {
	for name, c := range map[string]struct {
		text  string
		edits []voteEdit
		want  string
	}{
		"text another edit wrote": {"甲乙", []voteEdit{{"甲", "乙"}, {"乙", "丙"}}, "乙丙"},
		"overlapping matches":     {"然後然後然後", []voteEdit{{"然後然後", "然後"}}, "然後然後然後"},
		"overlapping edits":       {"代了三年", []voteEdit{{"代了", "待了"}, {"了三年", "過三年"}}, "待了三年"},
	} {
		if got := applyEdits(c.text, c.edits); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
