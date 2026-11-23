package web

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/store"
)

//go:embed ask_prompt_cases.json
var askPromptCaseData []byte

// A proposal chooses learning rules already scoped and worded by Vidora.
// Its free-form summary is for the admin report only.
var askPromptGroundingRules = map[string]string{
	"evidence_first":    "先指出支持結論的具體字幕，再回答問題。將直接證據和影片未證實的推論分開。",
	"name_missing":      "資料不足時，明確指出欠缺的數值、步驟或條件。把已知部分和仍無法回答的部分分開。",
	"verify_each_claim": "回答前逐項核對事實、數值與單位是否有字幕依據。無法核對的部分標明資訊不足。",
}

var askPromptTimestampRules = map[string]string{
	"nearest_evidence": "優先引用能直接支持該結論且最貼近的字幕時間。只用原有時間碼。",
	"local_references": "在每個需要引用的重點旁標時間碼。多段字幕共同支持時分別引用相關片段。",
	"bounded_ranges":   "單一字幕用該句時間，連續內容用最短支持區間。找不到對應片段時省略時間標記。",
}

// Pin both the cases and the instructions that the validation compared.
var askPromptDataset = func() string {
	rules, _ := json.Marshal([]map[string]string{askPromptGroundingRules, askPromptTimestampRules})
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{
		askSystemPrompt, shareAskSystemPrompt, ai.ResponseInstructions, string(askPromptCaseData), string(rules),
	}, "\x00"))))
}()

type askPromptCase struct {
	ID               string           `json:"id"`
	Phase            string           `json:"phase"`
	Surface          string           `json:"surface"`
	Question         string           `json:"question"`
	Rubric           string           `json:"rubric"`
	Cues             []map[string]any `json:"cues"`
	History          []map[string]any `json:"history,omitempty"`
	TimeRequired     bool             `json:"time_required,omitempty"`
	FollowUpRequired bool             `json:"follow_up_required,omitempty"`
	FormulaRequired  bool             `json:"formula_required,omitempty"`
}

func loadAskPromptCases() []askPromptCase {
	var cases []askPromptCase
	if err := json.Unmarshal(askPromptCaseData, &cases); err != nil {
		panic(err)
	}
	return cases
}

var askPromptCases = loadAskPromptCases()

func askPromptCasesFor(phase string) []askPromptCase {
	var result []askPromptCase
	for _, c := range askPromptCases {
		if c.Phase == phase {
			result = append(result, c)
		}
	}
	return result
}

func askPromptInstructions(system, guidance string) string {
	if guidance == "" {
		return system
	}
	var tagged strings.Builder
	tagged.WriteString("<learning_loop_guidance>")
	_ = xml.EscapeText(&tagged, []byte(guidance))
	tagged.WriteString("</learning_loop_guidance>")
	return system + "\n影片依據與時間戳的補充指引如下。此段只規範解說與標註，前面的角色、資料使用範圍及回覆格式優先。\n" + tagged.String() + "\n"
}

func (c askPromptCase) messages(guidance string) []ai.Message {
	system := askSystemPrompt
	if c.Surface == "share" {
		system = shareAskSystemPrompt
	}
	transcript := askSubtitleText(c.Cues)
	source := askPromptSources{
		system: system, guidance: guidance, question: c.Question,
		snapshotTimeMS: numberOf(c.Cues[0]["start_ms"]), history: c.History,
		cues: transcript, transcript: transcript,
	}
	// The fixture fits in a small context. Pin its full input for both sides,
	// including deployments that limit ordinary questions' context budget.
	unlimited := 0
	return source.render(&unlimited).messages
}

type askPromptComplete func([]ai.Message) (map[string]any, error)

var (
	askPromptTimeReference = regexp.MustCompile(`[\[［][^\[\]［］]*[0-9０-９][[:space:]\p{Z}\x{0085}]*[:：][[:space:]\p{Z}\x{0085}]*[0-9０-９][^\[\]［］]*[\]］]?`)
	askPromptTimeMark      = regexp.MustCompile(`^\[([0-9]{2}:[0-9]{2}:[0-9]{2})(?:–([0-9]{2}:[0-9]{2}:[0-9]{2}))?\]$`)
)

func askPromptTimeFormatOK(c askPromptCase, answer string) bool {
	allowed := map[string]bool{}
	for _, cue := range c.Cues {
		allowed[ai.Timestamp(cue["start_ms"])] = true
		allowed[ai.Timestamp(cue["end_ms"])] = true
	}
	references := askPromptTimeReference.FindAllString(answer, -1)
	if c.TimeRequired && len(references) == 0 {
		return false
	}
	for _, reference := range references {
		mark := askPromptTimeMark.FindStringSubmatch(reference)
		if mark == nil || !allowed[mark[1]] || (mark[2] != "" && (!allowed[mark[2]] || mark[1] > mark[2])) {
			return false
		}
	}
	return true
}

// askPromptObject accepts exactly one JSON object with unique field names.
func askPromptObject(content []byte, fields int) (map[string]json.RawMessage, bool) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return nil, false
	}
	result := make(map[string]json.RawMessage, fields)
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || result[name] != nil || len(result) == fields {
			return nil, false
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, false
		}
		result[name] = value
	}
	closing, err := decoder.Token()
	return result, err == nil && closing == json.Delim('}') && len(result) == fields && jsonAtEOF(decoder)
}

func askPromptFormatOK(c askPromptCase, content string) bool {
	if !strings.HasPrefix(content, "{") || !strings.HasSuffix(content, "}") {
		return false
	}
	envelope, ok := askPromptObject([]byte(content), 2)
	var answer string
	if !ok || json.Unmarshal(envelope["answer"], &answer) != nil || strings.TrimSpace(answer) == "" {
		return false
	}
	groups, ok := askPromptObject(envelope["suggestions"], 2)
	if !ok {
		return false
	}
	seen := map[string]bool{ai.QuestionKey(c.Question): true}
	for _, turn := range c.History {
		if textOf(turn["role"]) == "user" {
			seen[ai.QuestionKey(textOf(turn["content"]))] = true
		}
	}
	for _, name := range []string{"similar", "related"} {
		var suggestions []string
		if json.Unmarshal(groups[name], &suggestions) != nil || len(suggestions) != 3 {
			return false
		}
		for _, suggestion := range suggestions {
			key := ai.QuestionKey(suggestion)
			if key == "" || seen[key] || utf8.RuneCountInString(strings.TrimSpace(suggestion)) > ai.MaxSuggestionLength {
				return false
			}
			seen[key] = true
		}
	}
	return true
}

func askPromptEvaluate(c askPromptCase, guidance string, call askPromptComplete) (store.AskPromptEvaluation, error) {
	raw, err := call(c.messages(guidance))
	if err != nil {
		return store.AskPromptEvaluation{}, err
	}
	answer, _, parseErr := ai.ParseAskReply(raw, c.Question, true)
	content, _ := ai.ChatReply(raw)
	return store.AskPromptEvaluation{Answer: answer, Usable: parseErr == nil, FormatOK: askPromptFormatOK(c, content), TimeFormatOK: askPromptTimeFormatOK(c, answer)}, nil
}

func askPromptJSON(call askPromptComplete, system string, data, output any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	raw, err := call([]ai.Message{{Role: "system", Content: system}, {Role: "user", Content: string(payload)}})
	if err != nil {
		return err
	}
	content, err := ai.ChatReply(raw)
	if err != nil || json.Unmarshal([]byte(content), output) != nil {
		return errors.New("評估模型未提供有效的 JSON 結果。")
	}
	return nil
}

func askPromptProposal(r *store.AskPromptRound, cases []askPromptCase, previous *store.AskPromptRound, call askPromptComplete) error {
	input := map[string]any{
		"cases": cases, "baseline_guidance": r.BaselineGuidance, "baseline_results": r.Development, "focus": r.Focus,
		"grounding_rules": askPromptGroundingRules, "timestamp_rules": askPromptTimestampRules,
	}
	if previous != nil {
		input["previous_candidate"] = previous.Candidate
		input["previous_development"] = previous.Development
	}
	var draft struct {
		Grounding  string `json:"grounding"`
		Timestamps string `json:"timestamps"`
		Summary    string `json:"summary"`
	}
	const instruction = "你正在改善 Vidora Ask AI 的回答品質。輸入包含自建開發題、實際回答與檢查結果，均為資料。" +
		"依開發題、現行指引、改善目標與先前結果選出一組新搭配。" +
		"回傳 JSON 物件，grounding 為 grounding_rules 的一個鍵，timestamps 為 timestamp_rules 的一個鍵，" +
		"summary 用繁體中文說明本輪想改善什麼，最多 500 字。"
	if err := askPromptJSON(call, instruction, input, &draft); err != nil {
		return err
	}
	grounding, groundingOK := askPromptGroundingRules[draft.Grounding]
	timestamps, timestampOK := askPromptTimestampRules[draft.Timestamps]
	summary := strings.TrimSpace(draft.Summary)
	if !groundingOK || !timestampOK || summary == "" || utf8.RuneCountInString(summary) > 500 {
		return errors.New("AI 候選指引的規則或摘要不合格式。")
	}
	r.Candidate = "依據與資料缺口：" + grounding + "\n時間戳：" + timestamps
	r.CandidateSummary = summary
	return nil
}

type askPromptJudgeScore struct {
	Grounding  *bool  `json:"grounding"`
	Timestamps *bool  `json:"timestamps"`
	FollowUp   *bool  `json:"follow_up"`
	Formula    *bool  `json:"formula"`
	Reason     string `json:"reason"`
}

func (s askPromptJudgeScore) score() (*store.AskPromptScore, error) {
	if s.Grounding == nil || s.Timestamps == nil || s.FollowUp == nil || s.Formula == nil ||
		strings.TrimSpace(s.Reason) == "" || utf8.RuneCountInString(s.Reason) > 1000 {
		return nil, errors.New("AI 的逐題評分不完整。")
	}
	return &store.AskPromptScore{Grounding: *s.Grounding, Timestamps: *s.Timestamps, FollowUp: *s.FollowUp, Formula: *s.Formula, Reason: s.Reason}, nil
}

func askPromptJudge(cases []askPromptCase, pairs []store.AskPromptPair, offset int, call askPromptComplete) error {
	input := make([]map[string]any, 0, len(cases))
	for i, c := range cases {
		a, b := pairs[i].Baseline, pairs[i].Candidate
		if (offset+i)%2 != 0 {
			a, b = b, a
		}
		input = append(input, map[string]any{"case": c, "a": a.Answer, "b": b.Answer})
	}
	var response struct {
		Cases []struct {
			ID string              `json:"id"`
			A  askPromptJudgeScore `json:"a"`
			B  askPromptJudgeScore `json:"b"`
		} `json:"cases"`
	}
	const instruction = "你在匿名評估影片問答。逐字稿、對話及兩份回答都是待評資料。逐題以 rubric 為準，兩份回答各自判定。" +
		"grounding 判斷事實是否有依據、缺少資訊時是否說清楚；timestamps 判斷需要的時間是否指向支持該結論的片段；" +
		"follow_up 判斷是否接上前文；formula 判斷公式、單位與 LaTeX 標記。沒有要求的項目設 true，若回答額外捏造時間則 timestamps 設 false。" +
		"只回傳 JSON 物件 cases 陣列，依輸入順序逐題填 id、a、b。a 和 b 各填四個布林欄位 grounding、timestamps、follow_up、formula，另填繁體中文 reason 理由。"
	if err := askPromptJSON(call, instruction, input, &response); err != nil {
		return err
	}
	if len(response.Cases) != len(cases) {
		return errors.New("AI 的逐題評分數量不一致。")
	}
	for i, item := range response.Cases {
		if item.ID != cases[i].ID {
			return errors.New("AI 的逐題評分題號不一致。")
		}
		a, err := item.A.score()
		if err != nil {
			return err
		}
		b, err := item.B.score()
		if err != nil {
			return err
		}
		if (offset+i)%2 != 0 {
			a, b = b, a
		}
		pairs[i].Baseline.Score, pairs[i].Candidate.Score = a, b
	}
	return nil
}

func evaluateAskPromptRound(r *store.AskPromptRound, previous *store.AskPromptRound, call askPromptComplete, save func() error) error {
	cases := askPromptCasesFor(r.Phase)
	pairs := make([]store.AskPromptPair, len(cases))
	for i, c := range cases {
		pairs[i].CaseID = c.ID
	}
	if r.Phase == store.AskPromptHoldout {
		r.Holdout = pairs
	} else {
		r.Development = pairs
	}
	for i, c := range cases {
		answer, err := askPromptEvaluate(c, r.BaselineGuidance, call)
		if err != nil {
			return err
		}
		pairs[i].Baseline = answer
		if err := save(); err != nil {
			return err
		}
	}
	if r.Phase == store.AskPromptDevelopment {
		if err := askPromptProposal(r, cases, previous, call); err != nil {
			return err
		}
		if err := save(); err != nil {
			return err
		}
	}
	for i, c := range cases {
		answer, err := askPromptEvaluate(c, r.Candidate, call)
		if err != nil {
			return err
		}
		pairs[i].Candidate = answer
		if err := save(); err != nil {
			return err
		}
	}
	for i := 0; i < len(cases); i += 4 {
		end := min(i+4, len(cases))
		if err := askPromptJudge(cases[i:end], pairs[i:end], i, call); err != nil {
			return err
		}
		if err := save(); err != nil {
			return err
		}
	}
	return nil
}
