package db

import (
	"strings"
	"testing"
)

func TestPostgresBinds(t *testing.T) {
	query := `SELECT ?, '?''?', "?" /* ? */, $fn$?$fn$, ? -- ?` + "\nWHERE key = ?"
	want := `SELECT $1, '?''?', "?" /* ? */, $fn$?$fn$, $2 -- ?` + "\nWHERE key = $3"
	if got := postgresBinds(query); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPostgresTextPreservesContentsAndByteOrder(t *testing.T) {
	previous := ""
	for i, original := range []string{"", "\x00", "\x00\x01", "\x01", "\x02", "a", "原始\x00文字"} {
		encoded := EncodePostgresText(original)
		if strings.ContainsRune(encoded, 0) || DecodePostgresText(encoded) != original {
			t.Fatalf("text did not round-trip: %q", original)
		}
		if i > 0 && encoded <= previous {
			t.Fatalf("encoding changed byte order: %q <= %q", encoded, previous)
		}
		previous = encoded
	}
}
