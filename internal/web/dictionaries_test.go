package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/store"
)

func TestDictionariesAreWrittenAsLines(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	const spoken, read = "/api/dictionaries/" + store.DictionaryTranscription, "/api/dictionaries/" + store.DictionaryProofreading
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		answer := adminRequest(t, server, method, path, cookie, "application/json", body)
		if answer.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, answer.Code, answer.Body, want)
		}
		return decodeJSON(t, answer)
	}
	text := func(payload map[string]any, want string) {
		t.Helper()
		if payload["text"] != want {
			t.Errorf("text %q, want %q", payload["text"], want)
		}
	}
	result := func(payload map[string]any) string { data, _ := json.Marshal(payload["result"]); return string(data) }

	text(call(http.MethodGet, spoken, nil, 200), "")
	added := call(http.MethodPost, spoken, map[string]any{"add": "王小名,王曉名、王曉銘 > 王曉明\n扣八 → Kubernetes"}, 200)
	text(added, "扣八 > Kubernetes\n王小名,王曉名,王曉銘 > 王曉明")
	if got := result(added); got != `{"added":4,"moved":0,"removed":0,"unchanged":0}` {
		t.Errorf("result %s", got)
	}
	// The dictionary for the proofreading also takes right words alone, and a program may send lists.
	text(call(http.MethodPost, read, map[string]any{"add": []any{map[string]any{"wrong": []string{"人文", "仁聞"}, "right": "仁文"}, map[string]any{"right": "林語辰"}}}, 200), "人文,仁聞 > 仁文\n林語辰")
	text(call(http.MethodGet, read+"?q=%E8%AA%9E", nil, 200), "林語辰")

	// Editing an entry takes the old line and gives the new one. A new line that cannot be
	// read changes nothing.
	broken := call(http.MethodPost, spoken, map[string]any{"remove": "王小名,王曉名,王曉銘 > 王曉明", "add": "王小名 王曉明"}, 400)
	if problems, _ := broken["problems"].([]any); len(problems) != 1 || broken["field"] != "add" || !strings.HasPrefix(textOf(broken["error"]), "第 1 行：少了") {
		t.Errorf("problem %v", broken)
	}
	text(call(http.MethodPost, spoken, map[string]any{"remove": "王小名,王曉名,王曉銘 > 王曉明", "add": "王小名 > 王曉明"}, 200), "扣八 > Kubernetes\n王小名 > 王曉明")
	// A right word alone removes the whole entry.
	text(call(http.MethodPost, spoken, map[string]any{"remove": "Kubernetes"}, 200), "王小名 > 王曉明")

	// Replacing everything needs the revision that was read.
	revision := call(http.MethodGet, spoken, nil, 200)["revision"]
	replaced := call(http.MethodPut, spoken, map[string]any{"text": "甲 > 乙", "revision": revision}, 200)
	text(replaced, "甲 > 乙")
	text(call(http.MethodPut, spoken, map[string]any{"text": "丙 > 丁", "revision": revision}, 409), "甲 > 乙")
	text(call(http.MethodGet, read, nil, 200), "人文,仁聞 > 仁文\n林語辰")

	call(http.MethodPut, spoken, map[string]any{"revision": revision}, 400)
	call(http.MethodPost, spoken, map[string]any{}, 400)
	call(http.MethodPost, spoken, map[string]any{"add": 7}, 400)
	call(http.MethodGet, "/api/dictionaries/other", nil, 404)
	// The older address shows the same words, one row for each wrong one.
	rows, _ := call(http.MethodGet, "/api/correction-lexicon", nil, 200)["entries"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["source"] != "甲" {
		t.Errorf("rows %v", rows)
	}
	other := adminRequest(t, server, http.MethodGet, read, signedIn(t, manager, "someone@example.test"), "", nil)
	if other.Code == http.StatusOK && decodeJSON(t, other)["text"] != "" {
		t.Errorf("another account reads %s", other.Body)
	}
}
