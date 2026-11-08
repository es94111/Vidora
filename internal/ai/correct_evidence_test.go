package ai_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestTranscriptCorrectionFormatErrorEvidence(t *testing.T) {
	const reply = "not json：校正完成"
	calls := 0
	complete := func([]ai.Message, bool) (string, error) {
		calls++
		return reply, nil
	}
	items := []ai.CorrectionItem{{ID: 7, Text: "Helo"}}

	_, err := ai.CorrectTranscriptBatch(complete, items, ai.CorrectionRequest{})

	var format *ai.TranscriptCorrectionFormatError
	if !errors.As(err, &format) {
		t.Fatalf("error = %v (%T), want *ai.TranscriptCorrectionFormatError", err, err)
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
