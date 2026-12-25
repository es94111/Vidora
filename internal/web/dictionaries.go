package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/store"
)

// /api/dictionaries/{kind}: the two dictionaries of the signed-in account, written the way a
// person writes them, 王小名,王曉名 > 王曉明. See corrections.ParseDictionary.

const messageDictionaryStale = "辭典已在別的地方更新，請重新載入後再儲存。"

// apiDictionaries dispatches the requests of one dictionary.
func (s *Server) apiDictionaries(w http.ResponseWriter, r *http.Request) {
	if !s.requireAPIAccess(w, r) {
		return
	}
	kind := r.PathValue("kind")
	if kind != store.DictionaryTranscription && kind != store.DictionaryProofreading {
		s.writeError(w, http.StatusNotFound, messageAPINotFound)
		return
	}
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s.writeDictionary(w, r, http.StatusOK, owner, kind, map[string]any{})
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	var base *int64
	if raw, given := body["revision"]; given || r.Method == http.MethodPut {
		revision, valid := strictInteger(raw)
		if !valid {
			s.writeError(w, http.StatusBadRequest, "請提供讀取辭典時取得的非負整數 revision。")
			return
		}
		base = &revision
	}
	alone, replace := kind == store.DictionaryProofreading, r.Method == http.MethodPut
	fields := []string{"remove", "add"}
	if replace {
		fields = []string{"text"}
	}
	lists := map[string][]corrections.Rule{}
	for _, field := range fields {
		rules, problems, ok := dictionaryRules(body[field], alone || field == "remove")
		if !ok || replace && body[field] == nil {
			s.writeError(w, http.StatusBadRequest, field+" 必須是文字（每行一組「錯誤文字 > 正確文字」），或 [{\"wrong\":[…],\"right\":\"…\"}]。")
			return
		}
		if len(problems) > 0 { // nothing is saved, so no word of an entry that is being edited gets lost
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("第 %d 行：%s", problems[0].Line, problems[0].Reason), "field": field, "problems": problems})
			return
		}
		lists[field] = rules
	}
	for i, rule := range lists["remove"] {
		if rule.Source == rule.Target { // a right word alone stands for all that leads to it
			lists["remove"][i].Source = ""
		}
	}
	if !replace && len(lists["add"])+len(lists["remove"]) == 0 {
		s.writeError(w, http.StatusBadRequest, "請用 add 或 remove 給至少一組文字。")
		return
	}
	change, err := s.store.ChangeDictionary(r.Context(), owner, kind, lists["remove"], append(lists["add"], lists["text"]...), replace, base)
	var full *store.DictionaryFullError
	switch {
	case errors.As(err, &full):
		s.writeError(w, http.StatusBadRequest, full.Error())
	case errors.Is(err, store.ErrStaleRevision):
		s.writeDictionary(w, r, http.StatusConflict, owner, kind, map[string]any{"error": messageDictionaryStale})
	case err != nil:
		s.storeFailure(w, err)
	default:
		s.writeDictionary(w, r, http.StatusOK, owner, kind, map[string]any{"result": change})
	}
}

// dictionaryRules reads lines of text, or a list of entries. It reports false for anything else.
func dictionaryRules(value any, alone bool) ([]corrections.Rule, []corrections.Problem, bool) {
	text := ""
	switch given := value.(type) {
	case nil:
	case string:
		text = given
	case []any:
		entries := make([]corrections.Entry, len(given))
		for i, raw := range given {
			item, _ := raw.(map[string]any)
			right, isText := item["right"].(string)
			wrong, isList := item["wrong"].([]any)
			if !isText || corrections.Trim(right) == "" || strings.ContainsAny(right, "\r\n") || !isList && item["wrong"] != nil {
				return nil, nil, false
			}
			entries[i].Right = right
			for _, word := range wrong {
				word, isText := word.(string)
				if !isText || corrections.Trim(word) == "" || strings.ContainsAny(word, "\r\n") {
					return nil, nil, false
				}
				entries[i].Wrong = append(entries[i].Wrong, word)
			}
		}
		text = corrections.FormatDictionary(entries)
	default:
		return nil, nil, false
	}
	rules, problems := corrections.ParseDictionary(text, alone)
	return rules, problems, true
}

// writeDictionary answers with the dictionary as it is now, or the part that contains ?q=.
func (s *Server) writeDictionary(w http.ResponseWriter, r *http.Request, status int, owner, kind string, payload map[string]any) {
	rules, revision, err := s.store.Dictionary(r.Context(), owner, kind)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	entries := corrections.Entries(rules)
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
		entries = slices.DeleteFunc(entries, func(entry corrections.Entry) bool {
			return !slices.ContainsFunc(append([]string{entry.Right}, entry.Wrong...), func(word string) bool { return strings.Contains(strings.ToLower(word), q) })
		})
	}
	payload["kind"], payload["revision"], payload["count"] = kind, revision, len(rules)
	payload["limit"], payload["max_field_length"] = corrections.MaxRules, corrections.MaxFieldLength
	payload["entries"], payload["text"] = entries, corrections.FormatDictionary(entries)
	writeJSON(w, status, payload)
}
