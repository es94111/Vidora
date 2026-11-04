package jobs

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type detailOnlyError struct{ text string }

func (e *detailOnlyError) Error() string  { return "detail-only failed" }
func (e *detailOnlyError) Detail() string { return e.text }

type evidenceOnlyError struct{ text string }

func (e *evidenceOnlyError) Error() string    { return "evidence-only failed" }
func (e *evidenceOnlyError) Evidence() string { return e.text }

type evidenceAndDetailError struct{ detail, evidence string }

func (e *evidenceAndDetailError) Error() string    { return "both failed" }
func (e *evidenceAndDetailError) Detail() string   { return e.detail }
func (e *evidenceAndDetailError) Evidence() string { return e.evidence }

// errorDetailParts splits ErrorDetail's output into the message line, the
// optional section between it and the traceback, and the traceback itself.
func errorDetailParts(t *testing.T, err error) (message, extra, trace string) {
	t.Helper()
	out := ErrorDetail(err)
	split := strings.Index(out, "\n\nTraceback：\n")
	if split < 0 {
		t.Fatalf("ErrorDetail has no traceback section: %q", out)
	}
	head, trace := out[:split], out[split+2:]
	message, extra, _ = strings.Cut(head, "\n\n")
	return message, extra, trace
}

func TestErrorDetailShowsEvidenceBeforeTraceback(t *testing.T) {
	const text = "預期字幕數：1\n原始回覆：not json"
	message, extra, trace := errorDetailParts(t, &evidenceOnlyError{text: text})
	if !strings.HasSuffix(message, ": evidence-only failed") {
		t.Errorf("message line = %q", message)
	}
	if extra != text {
		t.Errorf("extra section = %q, want %q", extra, text)
	}
	if strings.Contains(trace, text) {
		t.Errorf("evidence leaked into the traceback section")
	}
}

func TestErrorDetailFindsEvidenceThroughWrapping(t *testing.T) {
	err := fmt.Errorf("第 2／49 批: %w", &evidenceOnlyError{text: "raw reply"})
	if _, extra, _ := errorDetailParts(t, err); extra != "raw reply" {
		t.Errorf("extra section = %q, want %q", extra, "raw reply")
	}
}

func TestErrorDetailKeepsDetailOnlyErrors(t *testing.T) {
	if _, extra, _ := errorDetailParts(t, &detailOnlyError{text: "from detail"}); extra != "from detail" {
		t.Errorf("extra section = %q, want %q", extra, "from detail")
	}
}

func TestErrorDetailPrefersDetailOverEvidence(t *testing.T) {
	_, extra, _ := errorDetailParts(t, &evidenceAndDetailError{detail: "from detail", evidence: "from evidence"})
	if extra != "from detail" {
		t.Errorf("extra section = %q, want %q", extra, "from detail")
	}
	if out := ErrorDetail(&evidenceAndDetailError{detail: "from detail", evidence: "from evidence"}); strings.Contains(out, "from evidence") {
		t.Errorf("evidence printed although Detail is set")
	}
}

func TestErrorDetailPrintsIdenticalDetailAndEvidenceOnce(t *testing.T) {
	out := ErrorDetail(&evidenceAndDetailError{detail: "same text", evidence: "same text"})
	if got := strings.Count(out, "same text"); got != 1 {
		t.Errorf("text printed %d times, want 1", got)
	}
}

func TestErrorDetailFallsBackToEvidenceWhenDetailIsBlank(t *testing.T) {
	_, extra, _ := errorDetailParts(t, &evidenceAndDetailError{detail: " \n ", evidence: "from evidence"})
	if extra != "from evidence" {
		t.Errorf("extra section = %q, want %q", extra, "from evidence")
	}
}

func TestErrorDetailOmitsEmptyExtras(t *testing.T) {
	for name, err := range map[string]error{
		"plain error":    errors.New("plain"),
		"blank evidence": &evidenceOnlyError{text: " \n\t "},
		"blank detail":   &detailOnlyError{text: "  "},
	} {
		t.Run(name, func(t *testing.T) {
			if _, extra, _ := errorDetailParts(t, err); extra != "" {
				t.Errorf("extra section = %q, want none", extra)
			}
		})
	}
}

func TestErrorDetailTruncatesEvidenceToExtraLimit(t *testing.T) {
	text := strings.Repeat("字", ErrorDetailExtraLimit+50)
	_, extra, _ := errorDetailParts(t, &evidenceOnlyError{text: text})
	if got := len([]rune(extra)); got != ErrorDetailExtraLimit {
		t.Errorf("extra section has %d runes, want %d", got, ErrorDetailExtraLimit)
	}
	if !strings.HasPrefix(text, extra) {
		t.Errorf("truncated evidence is not a prefix of the original")
	}

	exact := strings.Repeat("字", ErrorDetailExtraLimit)
	if _, extra, _ := errorDetailParts(t, &evidenceOnlyError{text: exact}); extra != exact {
		t.Errorf("evidence at the limit was changed")
	}
}
