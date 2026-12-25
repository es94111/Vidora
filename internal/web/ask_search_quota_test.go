package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/search"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

type localAskSearch struct{ calls int }

func (c *localAskSearch) Do(*http.Request) (*http.Response, error) {
	c.calls++
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"results":[]}`))}, nil
}
func TestAskSearchReservesOneQuestionBeforeKeywords(t *testing.T) {
	for _, limit := range []int{0, 1} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			f := newShareServer(t)
			f.server.usage = usage.New(f.handle, f.shares, nil)
			id := f.seedVideo()
			now := store.Now()
			if _, err := f.handle.Exec(`INSERT INTO admin_users(email,display_name,enabled,monthly_limit,membership_role,created_at,updated_at) VALUES (?, '', 1, ?, 'user', ?, ?) ON CONFLICT(email) DO UPDATE SET monthly_limit=excluded.monthly_limit`, shareTestOwner, limit, now, now); err != nil {
				t.Fatal(err)
			}
			if _, err := f.handle.Exec(`INSERT INTO transcript_segments(video_id,ordinal,start_ms,end_ms,source_text) VALUES (?,0,0,5000,'今天介紹相機。')`, id); err != nil {
				t.Fatal(err)
			}
			calls := mockAskReplies(t, f, []askProviderReply{{`{"keywords":"相機"}`, "stop"}, {`{"answer":"相機。"}`, "stop"}}, func(int) {})
			searchCalls := &localAskSearch{}
			f.server.search = &search.Service{Admin: admin.NewService(f.store, nil), Client: searchCalls, Now: time.Now, Getenv: func(k string) string {
				if k == "SERPKITE_API_KEY" {
					return "test-only"
				}
				return ""
			}}
			login := signedIn(t, f.auth, shareTestOwner)
			response := f.do(http.MethodPost, "/api/videos/"+id+"/ask", `{"question":"主題是什麼？","google_search":true}`, map[string]string{login.Name: login.Value})
			want := http.StatusOK
			if limit == 0 {
				want = http.StatusTooManyRequests
			}
			var charged int
			if err := f.handle.QueryRow("SELECT COALESCE(SUM(requests),0) FROM ai_monthly_usage").Scan(&charged); err != nil {
				t.Fatal(err)
			}
			if response.Code != want || len(calls()) != 2*limit || searchCalls.calls != limit || charged != limit {
				t.Fatalf("HTTP %d, model %d, search %d, charged %d: %s", response.Code, len(calls()), searchCalls.calls, charged, response.Body)
			}
		})
	}
}
