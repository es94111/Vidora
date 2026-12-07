package main

import (
	"os"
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

func TestRestoreConfigNeedsOnlyRepositorySettings(t *testing.T) {
	workDir := t.TempDir()
	if err := os.Chmod(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIDORA_BACKUP_WORK_DIR", workDir)
	t.Setenv("RESTIC_REPOSITORY", "s3:https://s3.example.test/vidora-backup/vidora")
	t.Setenv("RESTIC_PASSWORD", "synthetic-test-password")
	t.Setenv("VIDORA_BACKUP_SOURCE_BUCKET", "")
	if _, err := loadConfig(false); err != nil {
		t.Fatalf("restore configuration rejected: %v", err)
	}
	if _, err := loadConfig(true); err == nil {
		t.Fatal("backup configuration accepted without source bucket")
	}
	t.Setenv("VIDORA_BACKUP_SOURCE_BUCKET", "vidora-backup")
	if _, err := loadConfig(true); err == nil {
		t.Fatal("backup configuration accepted the source bucket as the repository")
	}
}
