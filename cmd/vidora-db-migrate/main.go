// Command vidora-db-migrate makes consistent SQLCipher snapshots and moves
// them to a fresh Vidora PostgreSQL database.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/dbmigrate"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "vidora-db-migrate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("用法：vidora-db-migrate <snapshot|import|verify> --source PATH [--target PATH]")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	source := flags.String("source", "", "SQLCipher 資料庫或快照")
	target := flags.String("target", "", "新快照的路徑（snapshot 專用）")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *source == "" || flags.NArg() != 0 {
		return errors.New("請以 --source 指定 SQLCipher 資料庫或快照")
	}
	key, err := db.KeyBytes(os.Getenv("VIDORA_DATABASE_KEY"))
	if err != nil {
		return err
	}
	if command == "snapshot" {
		if *target == "" {
			return errors.New("snapshot 需要 --target")
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(*source), archive.RestoreJournal)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("資料目錄有待完成的還原或無法檢查其狀態")
		}
		return db.Snapshot(ctx, *source, *target, key)
	}
	if command != "import" && command != "verify" || *target != "" {
		return errors.New("import 與 verify 使用 --source 和 VIDORA_DATABASE_URL")
	}
	snapshot, err := db.Open(ctx, *source, key, db.Options{ReadOnly: true})
	if err != nil {
		return err
	}
	defer snapshot.Close()
	conn, err := db.ConnectPostgres(ctx, os.Getenv("VIDORA_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	var result dbmigrate.Result
	if command == "import" {
		result, err = dbmigrate.Import(ctx, snapshot, conn)
	} else {
		result, err = dbmigrate.Verify(ctx, snapshot, conn)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
