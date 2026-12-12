package main

import (
	"slices"
	"testing"
)

func TestRetentionForgetArgs(t *testing.T) {
	want := []string{"forget", "--tag", completeTag,
		"--keep-daily", "7", "--keep-weekly", "12", "--keep-monthly", "3"}
	if got := retentionForgetArgs(); !slices.Equal(got, want) {
		t.Fatalf("retentionForgetArgs() = %v, want %v", got, want)
	}
}
