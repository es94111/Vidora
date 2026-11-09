package web

import (
	"testing"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// TestAskMustFailSeesAdminRefusals pins review 中風險 #5: *admin.Error now
// carries StatusCode(), so quota (429) and disabled (403) refusals reach the
// must-fail branch instead of hiding behind a 502 or a retrieval fallback.
func TestAskMustFailSeesAdminRefusals(t *testing.T) {
	if !askMustFail(admin.New(429, "已達本月 AI 請求配額")) {
		t.Fatal("429 refusal must fail the answer visibly")
	}
	if !askMustFail(admin.New(403, "此帳號已停用")) {
		t.Fatal("403 refusal must fail the answer visibly")
	}
	if askMustFail(admin.New(500, "內部錯誤")) {
		t.Fatal("a plain 500 may fall back to retrieval")
	}
	if !askMustFail(&share.Error{Status: 429, Message: "嘗試次數過多。"}) {
		t.Fatal("share 429 must fail the answer visibly")
	}
	// A validation error deliberately falls back to retrieval instead.
	if askMustFail(&store.ValidationError{Reason: "內容過長"}) {
		t.Fatal("a validation error may fall back to retrieval")
	}
}
