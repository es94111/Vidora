package proofread

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// chance is a reader, a judge and a recogniser that make things up. Their answers
// depend only on what they are shown, so an interrupted run can be compared with an
// undisturbed one.
type chance struct {
	seed  int64
	eager int // one word in so many is questioned
	cues  []Cue
	calls int
}

// takenFor lists what a word is mistaken for.
var takenFor = map[string][]string{
	"genie": {"GenAI", "genius"}, "GenAI": {"genie", "Jenny"}, "rest": {"reset", "west"}, "reset": {"rest"}, "index": {"in decks", "indexes"},
	"fifteen": {"fifty"}, "15": {"50"}, "can": {"can't"}, "MTDNN": {"MTDN", "MT-DNN"}, "MTDN": {"MTDNN", "MTDNX"}, "Realm": {"REM", "RE-M"},
	"REM": {"Realm", "remove"}, "realm": {"Realm", "rhythm"}, "bloat": {"blows", "float"}, "Raman": {"Rahman"}, "write": {"right"},
	"two": {"to", "too"}, "notes": {"nodes", "no"}, "data": {"date"}, "talk": {"took", "walk"}, "query": {"queries", "quarry"},
}

func (c *chance) dice(sides int, parts ...any) int {
	hash := fnv.New64a()
	fmt.Fprint(hash, c.seed, parts)
	return int(hash.Sum64()>>1) % sides
}

func (c *chance) complete(messages []ai.Message, _ bool) (string, error) {
	c.calls++
	system, prompt := messages[0].Content, messages[1].Content.(string)
	if c.dice(12, "unreadable", prompt) == 0 {
		return "抱歉", nil
	}
	rows, focus := []promptLine{}, ""
	for line := range strings.Lines(prompt) {
		row := promptLine{}
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &row) == nil {
			rows = append(rows, row)
		} else if strings.HasPrefix(line, "本輪重點") {
			focus = line
		}
	}
	fixes, doubts, answers := []any{}, []any{}, []any{}
	for _, row := range rows {
		if system == pairSystem {
			answers = append(answers, map[string]any{"n": row.N, "pick": []string{pickOne, pickForm, pickTwo}[c.dice(3, min(row.A, row.B))]})
			continue
		}
		if system == judgeSystem {
			a, b := c.dice(1000, row.A), c.dice(1000, row.B) // the better version, whichever side it is on
			pick := []string{"?", "X", "A"}[min(c.dice(8, min(a, b)), 2)]
			if pick == "A" && b > a {
				pick = "B"
			}
			answers = append(answers, map[string]any{"n": row.N, "pick": pick})
			continue
		}
		words := strings.Fields(row.Text)
		if row.ID == 0 || len(words) == 0 {
			continue
		}
		next := slices.Clone(words)
		for i, word := range words {
			core := strings.Trim(word, ".")
			if options := takenFor[core]; len(options) > 0 && c.dice(c.eager, "read", focus, row.ID, i, word, row.Heard) == 0 {
				next[i] = strings.Replace(word, core, options[c.dice(len(options), focus, row.ID, i)], 1)
			} else if c.dice(12*c.eager, "drop", focus, row.ID, i, word) == 0 {
				next[i] = ""
			}
		}
		if !slices.Equal(next, words) {
			fixes = append(fixes, map[string]any{"id": row.ID, "text": strings.Join(strings.Fields(strings.Join(next, " ")), " ")})
		}
		if at := c.dice(3*c.eager, "doubt", focus, row.ID, row.Text); at < len(words) {
			doubts = append(doubts, map[string]any{"id": row.ID, "quote": strings.Join(words[at:min(at+2, len(words))], " ")})
		}
	}
	reply, err := json.Marshal(map[string]any{"topic": "", "people": []string{"Raman"}, "fixes": fixes, "doubts": doubts, "answers": answers})
	return string(reply), err
}

func (c *chance) listen(clip Clip) (string, error) {
	if c.dice(15, "down", clip) == 0 {
		return "", errors.New("503")
	}
	said := []string{}
	for _, cue := range c.cues {
		if cue.StartMS >= clip.EndMS || cue.EndMS <= clip.StartMS {
			continue
		}
		for i, word := range strings.Fields(cue.Text) {
			if options := takenFor[word]; len(options) > 0 && c.dice(3, "hear", cue.ID, i) == 0 {
				word = options[c.dice(len(options), cue.ID, i)]
			}
			if c.dice(25, "miss", cue.ID, i) > 0 {
				said = append(said, word)
			}
		}
	}
	return strings.Join(said, " "), nil
}

func randomTalk(seed int64) (*chance, Options, func() Tools) {
	random := rand.New(rand.NewSource(seed))
	plain, risky := strings.Fields("the a we use this for that and then it is on with model every people think about large small table"), slices.Sorted(maps.Keys(takenFor))
	c, options, at := &chance{seed: seed, eager: 1 + random.Intn(6)}, Options{Rounds: 1 + random.Intn(7), Language: "en", Decided: map[int64]bool{}}, int64(0)
	for i := range 5 + random.Intn(40) {
		words := []string{}
		for range 2 + random.Intn(10) {
			if random.Intn(3) == 0 {
				words = append(words, risky[random.Intn(len(risky))])
			} else {
				words = append(words, plain[random.Intn(len(plain))])
			}
		}
		length := int64(1000 + random.Intn(9000))
		c.cues = append(c.cues, Cue{ID: int64(100 + 3*i), StartMS: at, EndMS: at + length, Text: strings.Join(words, " ") + []string{"", "."}[random.Intn(2)]})
		options.Decided[c.cues[i].ID] = random.Intn(8) == 0
		at += length + int64(random.Intn(2500))
	}
	independent, listens := random.Intn(2) == 0, random.Intn(4) > 0
	return c, options, func() Tools {
		tools := Tools{Complete: c.complete}
		if listens {
			tools.Listen, tools.Independent, tools.ListenMS = c.listen, independent, 600000
		}
		return tools
	}
}

// Whatever the models answer, a run keeps its promises.
func TestRandomTalks(t *testing.T) {
	known := map[string]bool{}
	for word, others := range takenFor {
		for _, words := range append(others, word) {
			for _, word := range strings.Fields(words) {
				known[word] = true
			}
		}
	}
	for seed := range int64(25) {
		c, options, tools := randomTalk(seed)
		for _, cue := range c.cues {
			for _, word := range strings.Fields(cue.Text) {
				known[strings.Trim(word, ".")] = true
			}
		}
		whole, err := Run(c.cues, options, tools(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(whole.Rounds) > options.Rounds {
			t.Errorf("seed %d: %d rounds of %d", seed, len(whole.Rounds), options.Rounds)
		}
		listed := map[int64]bool{}
		for _, change := range whole.Changes {
			listed[change.Cue] = true
		}
		for _, cue := range c.cues {
			text, changed := whole.Texts[cue.ID]
			if changed && options.Decided[cue.ID] {
				t.Errorf("seed %d: the line a person decided became %q", seed, text)
			}
			if changed && !listed[cue.ID] && len(compare(cue.Text, text).hunks) > 0 {
				t.Errorf("seed %d: %q became %q off the record", seed, cue.Text, text)
			}
			for _, word := range strings.Fields(text) {
				if !known[strings.Trim(word, ".")] {
					t.Errorf("seed %d: nobody wrote %q in %q", seed, word, text)
				}
			}
		}
		// Stopped after every single step, it ends the same way.
		calls, stop, saved := c.calls, errors.New("stopped"), []byte(nil)
		c.calls = 0
		for {
			step, state := tools(), (*State)(nil)
			step.Save = func(state *State) (err error) {
				if saved, err = json.Marshal(state); err == nil && state.Phase != phaseDone {
					err = stop
				}
				return err
			}
			if saved != nil {
				state = &State{}
				if err := json.Unmarshal(saved, state); err != nil {
					t.Fatal(err)
				}
			}
			resumed, err := Run(c.cues, options, step, state)
			if errors.Is(err, stop) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(resumed, whole) || c.calls != calls {
				t.Errorf("seed %d: %d requests instead of %d\n%+v\n%+v", seed, c.calls, calls, resumed, whole)
			}
			break
		}
	}
}
