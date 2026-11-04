package ai_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestTranslationFormatErrorEvidence(t *testing.T) {
	const reply = "not json：已翻譯完成"
	calls := 0
	complete := func([]ai.Message, bool) (string, error) {
		calls++
		return reply, nil
	}
	segments := []map[string]any{{"id": 0, "source_text": "Hello", "start_ms": 0, "end_ms": 1000}}

	_, err := ai.TranslateCueBatch(complete, segments, nil, "")

	var format *ai.TranslationFormatError
	if !errors.As(err, &format) {
		t.Fatalf("error = %v (%T), want *ai.TranslationFormatError", err, err)
	}
	if calls != 1 {
		t.Errorf("model calls = %d, want 1", calls)
	}
	var evidenced interface{ Evidence() string }
	if !errors.As(err, &evidenced) {
		t.Fatalf("%T does not expose Evidence()", err)
	}
	if evidenced.Evidence() != format.Detail {
		t.Errorf("Evidence() = %q, want Detail %q", evidenced.Evidence(), format.Detail)
	}
	for _, want := range []string{reply, "預期字幕數：1"} {
		if !strings.Contains(format.Evidence(), want) {
			t.Errorf("Evidence() is missing %q:\n%s", want, format.Evidence())
		}
	}
	if strings.Contains(format.Error(), reply) {
		t.Errorf("Error() quotes the reply: %q", format.Error())
	}
}
