// Command vidora-archive is the Go counterpart of `python -m vidora.restore`
// plus the archive inspection the Python CLI never exposed.
//
// The database key is read from VIDORA_DATABASE_KEY and never from arguments,
// so it cannot leak through the process list.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/db"
)

const (
	usage       = "usage: vidora-archive <verify|restore|recover> [archive] [--confirm RESTORE] [--acknowledge-separate-secrets]"
	exitFailure = 1
	exitUsage   = 2
	restoreWord = "RESTORE"
	timeLimit   = 30 * time.Minute
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(exitUsage)
	}
	command := os.Args[1]
	archivePath, flags := parse(os.Args[2:])
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()

	switch command {
	case "recover":
		if archivePath != "" {
			fmt.Fprintln(os.Stderr, "vidora-archive: --recover does not accept an archive path")
			os.Exit(exitUsage)
		}
		recoverArchive(ctx)
	case "verify":
		if archivePath == "" {
			fmt.Fprintln(os.Stderr, "vidora-archive: verify requires an archive path")
			os.Exit(exitUsage)
		}
		verifyArchive(ctx, archivePath)
	case "restore":
		if archivePath == "" || flags["confirm"] != restoreWord {
			fmt.Fprintln(os.Stderr, "vidora-archive: an archive path and --confirm RESTORE are required")
			os.Exit(exitUsage)
		}
		restoreArchive(ctx, archivePath, flags)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(exitUsage)
	}
}

// parse splits the positional archive from the long flags the CLI accepts, so
// "--confirm RESTORE" and "--confirm=RESTORE" behave the same.
func parse(arguments []string) (string, map[string]string) {
	flags := map[string]string{}
	positional := ""
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if !strings.HasPrefix(argument, "--") {
			if positional == "" {
				positional = argument
			}
			continue
		}
		name := strings.TrimPrefix(argument, "--")
		if equals := strings.Index(name, "="); equals >= 0 {
			flags[name[:equals]] = name[equals+1:]
			continue
		}
		if name == "confirm" && index+1 < len(arguments) && !strings.HasPrefix(arguments[index+1], "--") {
			flags[name] = arguments[index+1]
			index++
			continue
		}
		flags[name] = "true"
	}
	return positional, flags
}

// connect opens the data directory and database exactly like the server does.
func connect(ctx context.Context) (*archive.Service, error) {
	dataDir := strings.TrimSpace(os.Getenv("VIDORA_DATA_DIR"))
	if dataDir == "" {
		dataDir = "./data"
	}
	absolute, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	rawKey := os.Getenv("VIDORA_DATABASE_KEY")
	key, err := db.KeyBytes(rawKey)
	if err != nil {
		return nil, err
	}
	return archive.Connect(ctx, config.Config{DataDir: absolute, DatabaseKey: rawKey}, key)
}

func recoverArchive(ctx context.Context) {
	service, err := connect(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Recovery failed: "+err.Error())
		os.Exit(exitFailure)
	}
	defer service.Close()
	result, err := service.RecoverPending(ctx, "offline-cli")
	if err != nil {
		fmt.Fprintln(os.Stderr, "Recovery failed: "+err.Error())
		os.Exit(exitFailure)
	}
	if result == nil || !result.Recovered {
		// Matches `json.dumps(result or {"recovered": False})` in restore.py.
		emit(map[string]any{"recovered": false})
		return
	}
	emit(result)
}

func restoreArchive(ctx context.Context, archivePath string, flags map[string]string) {
	service, err := connect(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Restore refused/failed: "+err.Error())
		os.Exit(exitFailure)
	}
	defer service.Close()
	result, err := service.Restore(ctx, archivePath, archive.RestoreOptions{
		Confirmed:                  true,
		AcknowledgeSeparateSecrets: flags["acknowledge-separate-secrets"] == "true",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Restore refused/failed: "+err.Error())
		os.Exit(exitFailure)
	}
	emit(result)
}

func verifyArchive(ctx context.Context, archivePath string) {
	key, err := db.KeyBytes(os.Getenv("VIDORA_DATABASE_KEY"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Verification failed: "+err.Error())
		os.Exit(exitFailure)
	}
	stage, err := os.MkdirTemp("", "vidora-verify-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "Verification failed: "+err.Error())
		os.Exit(exitFailure)
	}
	defer os.RemoveAll(stage)
	result, err := archive.VerifyArchive(archivePath, stage, archive.VerifyOptions{
		Key:   key,
		Limit: archive.HardBytes,
		CheckDatabase: func(path string, schema int) ([]string, error) {
			_, references, err := archive.CheckDB(ctx, path, key, &schema)
			return references, err
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Verification failed: "+err.Error())
		os.Exit(exitFailure)
	}
	emit(result.Manifest)
}

// emit prints compact JSON: the shape json.dumps produces, minus whitespace.
func emit(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, "vidora-archive:", err)
		os.Exit(exitFailure)
	}
}
