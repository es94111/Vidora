package main

import (
	"strings"
	"testing"
)

func TestRestoreListKeepsObjectsAndSkipsDefaultSchemaCreation(t *testing.T) {
	const original = "; Dependencies\n4; 2615 2200 SCHEMA - public pg_database_owner\n" +
		"8; 2615 17111 SCHEMA - other vidora\n9; 1259 18000 TABLE public videos vidora\n"
	const skipped = "4; 2615 2200 SCHEMA - public pg_database_owner"
	want := strings.Replace(original, skipped, ";"+skipped, 1)
	if got := string(restoreList([]byte(original))); got != want {
		t.Fatalf("restore TOC = %q, want %q", got, want)
	}
}
