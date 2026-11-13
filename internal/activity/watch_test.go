package activity

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// decodeBody reads a request body the way the HTTP layer does: integer and
// fractional literals stay distinguishable as json.Number.
func decodeBody(t *testing.T, body string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.UseNumber()
	payload := map[string]any{}
	if err := decoder.Decode(&payload); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return payload
}

func parseFixture() *Service {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	return &Service{Now: func() time.Time { return now }}
}

func TestParseEventAcceptsIntegerLiterals(t *testing.T) {
	event, err := parseFixture().parseEvent(decodeBody(t,
		`{"session_id":"abcdefgh","event":"progress","event":"heartbeat",`+
			`"position":12,"duration":600,"watch_seconds":30}`), MaxDurationSeconds)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if event.position != 12 || event.duration != 600 || event.seconds != 30 {
		t.Fatalf("event = %+v", event)
	}
	if event.event != "heartbeat" {
		t.Fatalf("event name = %q", event.event)
	}
}

func TestParseEventRejectsWrongNumberShapes(t *testing.T) {
	base := `"session_id":"abcdefgh","event":"pause","duration":600,"watch_seconds":30`
	for name, body := range map[string]string{
		"string position":   `{` + base + `,"position":"12"}`,
		"boolean position":  `{` + base + `,"position":true}`,
		"null position":     `{` + base + `,"position":null}`,
		"negative position": `{` + base + `,"position":-1}`,
		// A fractional position is legal; only integer fields refuse it.
		"zero duration": `{"session_id":"abcdefgh","event":"pause","position":0,"duration":0,"watch_seconds":0}`,
		"unknown event": `{"session_id":"abcdefgh","event":"resume","position":0,"duration":1,"watch_seconds":0}`,
		"short session": `{"session_id":"ab","event":"pause","position":0,"duration":1,"watch_seconds":0}`,
		"extra field":   `{` + base + `,"position":1,"owner":"someone"}`,
		"past duration": `{` + base + `,"position":603}`,
	} {
		if _, err := parseFixture().parseEvent(decodeBody(t, body), MaxDurationSeconds); err == nil {
			t.Fatalf("%s was accepted: %s", name, body)
		}
	}
}

func TestParseEventAcceptsLongVideoTimeWithMatchingLimit(t *testing.T) {
	const seconds = 8*24*3600 + 1
	payload := decodeBody(t,
		`{"session_id":"abcdefgh","event":"start","position":691200,"duration":691201,"watch_seconds":0}`)
	if _, err := parseFixture().parseEvent(payload, MaxDurationSeconds); err == nil {
		t.Fatal("unknown-length videos must still reject implausibly long events")
	}
	parsed, err := parseFixture().parseEvent(payload, seconds+2)
	if err != nil || parsed.position != seconds-1 || parsed.duration != seconds {
		t.Fatalf("long video event = %+v, err %v", parsed, err)
	}
}

func TestParseEventKeepsSequencedLiteralsDistinct(t *testing.T) {
	now := parseFixture().Now()
	occurred := now.Add(-time.Minute).UnixMilli()
	event, err := parseFixture().parseEvent(decodeBody(t,
		`{"session_id":"abcdefgh","event":"heartbeat","position":1.5,"duration":60,`+
			`"watch_seconds":2,"sequence":0,"occurred_at":`+jsonInt(occurred)+`}`), MaxDurationSeconds)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if event.sequence == nil || *event.sequence != 0 {
		t.Fatalf("sequence = %v", event.sequence)
	}
	if !event.occurred.Equal(time.UnixMilli(occurred).UTC()) {
		t.Fatalf("occurred = %v", event.occurred)
	}
}

// TestWholeNumberRejectsFractionLiterals pins Python's `type(value) is int`:
// 5.0 is a float, and floats are not sequence numbers.
func TestWholeNumberRejectsFractionLiterals(t *testing.T) {
	if _, ok := wholeNumber(json.Number("5")); !ok {
		t.Fatal("integer literal rejected")
	}
	for _, literal := range []string{"5.0", "5e3", "-1.5"} {
		if _, ok := wholeNumber(json.Number(literal)); ok {
			t.Fatalf("%s accepted", literal)
		}
	}
}

func jsonInt(value int64) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}
