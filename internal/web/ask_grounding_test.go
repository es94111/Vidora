package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/usage"
)

type groundedReply struct {
	Answer   string `json:"answer"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
		Sources []any  `json:"sources"`
	} `json:"messages"`
	Sources []struct {
		StartMS int64  `json:"start_ms"`
		Text    string `json:"translated_text"`
	} `json:"sources"`
	Citations []struct {
		StartMS int64  `json:"start_ms"`
		Text    string `json:"text"`
	} `json:"citations"`
}

// Both places to ask in show times that lead to what the answer says, and list the lines it
// rests on instead of those that merely share words with the question.
func TestAnswersRestOnTheTranscript(t *testing.T) {
	type talk struct {
		said, translated []string // a line every ten seconds
		sentence         []int    // the lines that one translated sentence covers
		answer, want     string
		sources, read    []string
	}
	for name, c := range map[string]talk{
		"in Chinese": {
			said:   []string{"大家好今天谈重点整理", "先建立信任感客户才愿意听", "接着询问客户的痛点", "分期付款可以降低门槛", "最后整理今天的重点"},
			answer: "# 重點\n\n- 先建立信任感，客戶才願意聽 [00:00:10]\n- 分期付款可以降低門檻 [03:01:00–03:09:00]",
			want:   "# 重點\n\n- 先建立信任感，客戶才願意聽 [00:00:10]\n- 分期付款可以降低門檻 [00:00:30–00:00:39]",
			// The question asks for 重點, which only the first and the last line mention.
			sources: []string{"先建立信任感客戶才願意聽", "分期付款可以降低門檻"},
			read: []string{"[00:00:00–00:00:09] 大家好今天談重點整理", "[00:00:10–00:00:19] 先建立信任感客戶才願意聽", "[00:00:20–00:00:29] 接著詢問客戶的痛點",
				"[00:00:30–00:00:39] 分期付款可以降低門檻", "[00:00:40–00:00:49] 最後整理今天的重點"},
		},
		"translated by the sentence": {
			said:       []string{"Welcome everybody.", "Installments make it", "much easier to decide.", "Never lower the price."},
			translated: []string{"歡迎大家。", "分期付款讓客戶更容易做決定。", "", "絕對不要降價。"},
			sentence:   []int{1, 2},
			answer:     "分期付款讓客戶更容易做決定 [09:00:00]。",
			want:       "分期付款讓客戶更容易做決定 [00:00:10]。",
			sources:    []string{"分期付款讓客戶更容易做決定。"},
			read: []string{"[00:00:00–00:00:09] 原文：Welcome everybody.", "繁中：歡迎大家。",
				"[00:00:10–00:00:29] 原文：Installments make it much easier to decide.", "繁中：分期付款讓客戶更容易做決定。",
				"[00:00:30–00:00:39] 原文：Never lower the price.", "繁中：絕對不要降價。"},
		},
	} {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, shared=%v", name, shared), func(t *testing.T) {
				fixture := newShareServer(t)
				fixture.server.usage = usage.New(fixture.handle, fixture.shares, nil)
				videoID := fixture.seedVideo()
				run := func(statement string, args ...any) {
					t.Helper()
					if _, err := fixture.handle.Exec(statement, args...); err != nil {
						t.Fatal(err)
					}
				}
				run(`UPDATE videos SET duration_ms = ? WHERE id = ?`, len(c.said)*10000, videoID)
				for i, line := range c.said {
					translated := ""
					if c.translated != nil {
						translated = c.translated[i]
					}
					run(`INSERT INTO transcript_segments(id, video_id, ordinal, start_ms, end_ms, source_text, translated_text) VALUES (?, ?, ?, ?, ?, ?, ?)`,
						101+i, videoID, i, i*10000, i*10000+9000, line, translated)
				}
				if c.sentence != nil {
					first, last := c.sentence[0], c.sentence[len(c.sentence)-1]
					run(`INSERT INTO translation_cues(video_id, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json) VALUES (?, 0, ?, ?, ?, ?, '[]')`,
						videoID, first*10000, last*10000+9000, c.translated[first], fmt.Sprintf(`["%d","%d"]`, 101+first, 101+last))
				}
				login := signedIn(t, fixture.auth, shareTestOwner)
				path, history, cookies := "/api/videos/"+videoID+"/ask", "/api/videos/"+videoID+"/chat", map[string]string{login.Name: login.Value}
				if shared {
					token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true, "ai_anonymous_limit": 1})
					view, _ := openShareView(t, fixture, token, `{}`)
					path, cookies = "/s/"+token+"/ai", map[string]string{share.ViewCookie: view, guestCookieName: strings.Repeat("a", 32)}
					history = path
				}
				encoded, _ := json.Marshal(map[string]any{"answer": c.answer})
				calls := mockAskReplies(t, fixture, []askProviderReply{{string(encoded), "stop"}}, func(int) {})
				response := fixture.do(http.MethodPost, path, `{"question":"這部影片的重點是什麼？","generation_id":"11111111-2222-3333-4444-555555555555","request_id":"grounded-answer","snapshot_time_ms":35000}`, cookies)
				var reply, stored groundedReply
				if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || response.Code != http.StatusOK {
					t.Fatalf("%d %s", response.Code, response.Body.String())
				}
				if err := json.Unmarshal(fixture.do(http.MethodGet, history, "", cookies).Body.Bytes(), &stored); err != nil || len(stored.Messages) != 2 {
					t.Fatalf("history: %v %+v", err, stored)
				}
				if saved := stored.Messages[1]; reply.Answer != c.want || saved.Content != c.want || len(saved.Sources) != len(c.sources) {
					t.Errorf("answer:\n%s\nsaved: %+v\nwant:\n%s", reply.Answer, saved, c.want)
				}
				sources, citations := []string{}, []string{}
				for i, source := range reply.Sources {
					sources = append(sources, source.Text)
					if reply.Citations[i].StartMS == source.StartMS {
						citations = append(citations, reply.Citations[i].Text)
					}
				}
				if !slices.Equal(sources, c.sources) || !slices.Equal(citations, c.sources) {
					t.Errorf("sources %q, citations %q", sources, citations)
				}
				for _, element := range decodeAskPromptXML(t, askPromptParts(t, calls()[0].Messages)) {
					if element.XMLName.Local == "transcript" && !slices.Equal(strings.Split(element.Text, "\n"), c.read) {
						t.Errorf("the model read %q", element.Text)
					}
				}
			})
		}
	}
}

// A question about "this part" is about what is said there. Among a whole transcript the
// model looked for it in other places.
func TestQuestionCarriesWhatIsSaidAtThatMoment(t *testing.T) {
	segments := []map[string]any{}
	for i, line := range []string{"開場白。", "先談信任感。", "再談客戶的痛點。", "接著談價格。", "最後是總結。"} {
		segments = append(segments, map[string]any{"id": int64(i + 1), "start_ms": int64(i) * 60000, "end_ms": int64(i)*60000 + 50000, "source_text": line, "translated_text": line})
	}
	unlimited, passages := 0, []string{}
	for _, at := range []int64{130000, 0} {
		prompt := askPromptSources{question: "這段在說什麼？", snapshotTimeMS: at, segments: segments}.render(&unlimited)
		for _, element := range decodeAskPromptXML(t, askPromptParts(t, prompt.messages)) {
			if element.XMLName.Local == "passage_at_video_time" {
				passages = append(passages, element.Text)
			}
		}
	}
	if want := []string{"[00:01:00–00:01:50] 先談信任感。\n[00:02:00–00:02:50] 再談客戶的痛點。\n[00:03:00–00:03:50] 接著談價格。",
		"[00:00:00–00:00:50] 開場白。\n[00:01:00–00:01:50] 先談信任感。"}; !slices.Equal(passages, want) {
		t.Errorf("passages %q", passages)
	}
}
