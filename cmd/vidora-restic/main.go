// vidora-restic backs up PostgreSQL and its private S3 media independently of
// the application server. Restore extracts a verified bundle for recovery.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"
)

const usage = "vidora-restic schedule | serve | health | init | backup | snapshots | check | restore <snapshot-id>"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("Vidora 備份工作失敗", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	if (args[0] == "restore" && len(args) != 2) || (args[0] != "restore" && len(args) != 1) {
		return errors.New(usage)
	}
	if args[0] == "health" {
		return checkControlHealth(ctx)
	}
	sourceRequired := args[0] == "schedule" || args[0] == "serve" || args[0] == "backup" || args[0] == "init"
	settings, err := loadConfig(sourceRequired)
	if err != nil {
		return err
	}
	if args[0] == "schedule" || args[0] == "serve" {
		unlock, err := lockFile(filepath.Join(settings.workDir, ".scheduler.lock"))
		if err != nil {
			return err
		}
		defer unlock()
		if args[0] == "serve" {
			return serveControl(ctx, settings)
		}
		return schedule(ctx)
	}
	unlock, err := lockWorkDir(settings.workDir)
	if err != nil {
		return err
	}
	defer unlock()
	switch args[0] {
	case "init":
		_, err = settings.restic(ctx, "", "init")
		if err == nil {
			slog.Info("Restic 儲存庫已初始化")
		}
	case "backup":
		_, err = settings.backup(ctx, "")
	case "snapshots":
		var snapshots []resticSnapshot
		snapshots, err = settings.snapshots(ctx, completeTag)
		for _, snapshot := range snapshots {
			fmt.Printf("%s  %s\n", snapshot.ID, snapshot.Time)
		}
	case "check":
		_, err = settings.restic(ctx, "", "check", "--read-data")
		if err == nil {
			slog.Info("Restic 儲存庫完整性檢查通過")
		}
	case "restore":
		err = settings.restore(ctx, args[1])
	default:
		return errors.New(usage)
	}
	return err
}

func schedule(ctx context.Context) error {
	zone, err := time.LoadLocation("Asia/Taipei")
	if err != nil {
		return err
	}
	at := os.Getenv("VIDORA_BACKUP_AT")
	if at == "" {
		at = "23:40"
	}
	clock, err := time.Parse("15:04", at)
	if err != nil {
		return errors.New("VIDORA_BACKUP_AT 必須是 24 小時制的 HH:MM")
	}
	for {
		now := time.Now().In(zone)
		next := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, zone)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		slog.Info("等待每日 Vidora 備份", "next", next)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
			if err := run(ctx, []string{"backup"}); err != nil {
				slog.Error("每日 Vidora 備份失敗", "error", err)
			}
		}
	}
}
