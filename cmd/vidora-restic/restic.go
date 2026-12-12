package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const pendingTag = "vidora-pending"
const completeTag = "vidora-complete"

// Retention policy for completed snapshots: keep the last 7 daily,
// 12 weekly and 3 monthly snapshots. Restic keeps a snapshot when any
// rule matches, so this retains roughly three months of history with
// daily granularity for the most recent week.
const (
	retentionKeepDaily   = 7
	retentionKeepWeekly  = 12
	retentionKeepMonthly = 3
)

func retentionForgetArgs() []string {
	return []string{"forget", "--tag", completeTag,
		"--keep-daily", strconv.Itoa(retentionKeepDaily),
		"--keep-weekly", strconv.Itoa(retentionKeepWeekly),
		"--keep-monthly", strconv.Itoa(retentionKeepMonthly)}
}

// applyRetention forgets snapshots outside the retention policy and
// prunes their data. Incomplete (pending) snapshots from failed runs
// keep only the most recent one for debugging. The caller treats a
// retention failure as non-fatal: the new snapshot is already safe and
// the next run retries.
func (c config) applyRetention(ctx context.Context) error {
	if _, err := c.restic(ctx, "", retentionForgetArgs()...); err != nil {
		return err
	}
	if _, err := c.restic(ctx, "", "forget", "--tag", pendingTag, "--keep-last", "1"); err != nil {
		return err
	}
	// Prune refuses the single-connection limit used elsewhere.
	_, err := c.resticConnections(ctx, 2, "prune")
	return err
}

type resticSnapshot struct {
	ID   string   `json:"id"`
	Time string   `json:"time"`
	Tags []string `json:"tags"`
}

func (c config) restic(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return c.resticIn(ctx, dir, 1, args...)
}

func (c config) resticConnections(ctx context.Context, connections int, args ...string) ([]byte, error) {
	return c.resticIn(ctx, "", connections, args...)
}

func (c config) resticIn(ctx context.Context, dir string, connections int, args ...string) ([]byte, error) {
	limit := strconv.FormatInt(c.limitKiB, 10)
	flags := []string{"--cache-dir", filepath.Join(c.workDir, "restic-cache"),
		"--limit-upload", limit, "--limit-download", limit,
		"-o", "s3.connections=" + strconv.Itoa(connections), "-o", "s3.bucket-lookup=path"}
	return runCommand(ctx, dir, os.Environ(), "restic", append(flags, args...)...)
}

func (c config) snapshots(ctx context.Context, tags string) ([]resticSnapshot, error) {
	output, err := c.restic(ctx, "", "snapshots", "--json", "--tag", tags)
	if err != nil {
		return nil, err
	}
	var snapshots []resticSnapshot
	if err := json.Unmarshal(output, &snapshots); err != nil {
		return nil, errors.New("無法讀取 Restic 快照清單")
	}
	return snapshots, nil
}

func fullDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// runCommand forwards cancellation so Restic can release its repository lock.
func runCommand(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 30 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err == nil {
		return output, nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s 已中斷：%w", name, ctx.Err())
	}
	detail := stderr.String()
	if detail == "" && name == "restic" {
		// Restic writes some errors to stdout with --json.
		var event struct {
			Message string `json:"message"`
		}
		for line := range bytes.Lines(output) {
			if json.Unmarshal(line, &event) == nil && event.Message != "" {
				detail = strings.SplitN(event.Message, "\n", 2)[0]
			}
		}
	}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if value != "" && (strings.Contains(key, "PASSWORD") || strings.Contains(key, "SECRET_ACCESS_KEY") ||
			strings.Contains(key, "ACCESS_KEY_ID") || strings.HasSuffix(key, "DATABASE_URL") || strings.HasSuffix(key, "SESSION_TOKEN")) {
			detail = strings.ReplaceAll(detail, value, "[已遮蔽]")
		}
	}
	if len(detail) > 1024 {
		detail = detail[:1024]
	}
	if detail == "" {
		return nil, fmt.Errorf("%s：%w", name, err)
	}
	return nil, fmt.Errorf("%s：%w，%s", name, err, strings.TrimSpace(detail))
}
