package chapters

import (
	"fmt"

	"github.com/es94111/vidora/internal/ai"
)

// Invalid reports a user-correctable validation failure: the exact class
// vidora/chapters.py raises ValueError for. The HTTP layer answers these with
// 400 and their message; only unexpected failures deserve the internal-error
// envelope.
type Invalid struct {
	Message string
}

func (e *Invalid) Error() string { return e.Message }

// invalid builds one validation error with a fixed message.
func invalid(message string) error {
	return &Invalid{Message: message}
}

// invalidf builds one validation error with a formatted message.
func invalidf(format string, args ...any) error {
	return &Invalid{Message: fmt.Sprintf(format, args...)}
}

// ErrRevision is the exact message vidora.chapters.revision raises.
var ErrRevision = invalid("expected_revision 必須是非負整數。")

// Conflict messages shared by the store and the HTTP layer.
const (
	ConflictRevision  = "小節已被其他視窗更新，請重新載入後再操作。"
	ConflictOverwrite = "已有儲存的小節，請明確確認覆寫後再產生。"
	ConflictSource    = "影片或字幕已變更，請重新確認並建立產生工作。"
)

// Revision validates an expected chapter revision exactly like
// vidora.chapters.revision: a non-negative JSON integer and nothing else. A
// float, a string or a boolean is refused rather than coerced, because the
// revision guards a lost update.
func Revision(value any) (int64, error) {
	number, ok := ai.PyInt(value)
	if !ok || number < 0 {
		return 0, ErrRevision
	}
	return int64(number), nil
}

// Conflict reports that the chapter revision or its captured source no longer
// matches. In Python this is ChapterConflict, a ValueError subclass; here it is
// its own type so the HTTP layer can answer 409 while every other validation
// error stays 400.
type Conflict struct {
	Message string
}

func (c *Conflict) Error() string { return c.Message }
