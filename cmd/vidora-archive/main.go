// Command vidora-archive restores and inspects Vidora backup archives. It
// replaces the `python -m vidora.restore` CLI that shipped before v1.46.0 and
// adds the archive inspection that CLI never exposed.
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

	"github.com/es94111/vidora/internal/legacy"
	"github.com/es94111/vidora/internal/version"
)

const (
	usage          = "usage: vidora-archive <verify|restore|recover|encrypt-storage> [archive] [--confirm RESTORE] [--acknowledge-separate-secrets]\n       vidora-archive encrypt-storage <database|archive> SOURCE DESTINATION --confirm ENCRYPT"
	exitFailure    = 1
	exitUsage      = 2
	restoreWord    = "RESTORE"
	encryptWord    = "ENCRYPT"
	timeLimit      = 30 * time.Minute
	encryptFailMsg = "Encryption conversion refused/failed; source preserved. Check key, source integrity/format, destination and available space."
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(exitUsage)
	}
	command := os.Args[1]
	positional, flags := parse(os.Args[2:])
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()

	switch command {
	case "recover":
		if len(positional) != 0 {
			fmt.Fprintln(os.Stderr, "vidora-archive: --recover does not accept an archive path")
			os.Exit(exitUsage)
		}
		recoverArchive(ctx)
	case "verify":
		if len(positional) != 1 {
			fmt.Fprintln(os.Stderr, "vidora-archive: verify requires an archive path")
			os.Exit(exitUsage)
		}
		verifyArchive(ctx, positional[0])
	case "restore":
		if len(positional) != 1 || flags["confirm"] != restoreWord {
			fmt.Fprintln(os.Stderr, "vidora-archive: an archive path and --confirm RESTORE are required")
			os.Exit(exitUsage)
		}
		restoreArchive(ctx, positional[0], flags)
	case "encrypt-storage":
		if len(positional) != 3 || flags["confirm"] != encryptWord {
			fmt.Fprintln(os.Stderr, "vidora-archive: a kind, source, destination and --confirm ENCRYPT are required")
			os.Exit(exitUsage)
		}
		encryptStorage(ctx, positional[0], positional[1], positional[2])
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(exitUsage)
	}
}

// parse splits the positional arguments from the long flags the CLI accepts,
// so "--confirm RESTORE" and "--confirm=RESTORE" behave the same.
func parse(arguments []string) ([]string, map[string]string) {
	flags := map[string]string{}
	positional := []string{}
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if !strings.HasPrefix(argument, "--") {
			positional = append(positional, argument)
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
	if strings.TrimSpace(os.Getenv("VIDORA_DATABASE_DRIVER")) == string(config.DatabasePostgres) {
		return nil, fmt.Errorf("PostgreSQL 使用資料庫備份還原；請在獨立的 SQLite 環境還原 .vdb")
	}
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

// encryptStorage converts a stopped deployment's plaintext SQLite database or a
// pre-v1.46.0 legacy ZIP backup into the encrypted format. The source is never
// modified, which is why the conversion is a separate explicit command.
func encryptStorage(ctx context.Context, kind, source, destination string) {
	key, err := db.KeyBytes(os.Getenv("VIDORA_DATABASE_KEY"))
	if err != nil {
		fmt.Fprintln(os.Stderr, encryptFailMsg)
		os.Exit(exitFailure)
	}
	var result legacy.Result
	switch kind {
	case "database":
		result, err = legacy.ConvertDatabase(ctx, source, destination, key)
	case "archive":
		result, err = legacy.ConvertArchive(ctx, source, destination, key, version.Version)
	default:
		fmt.Fprintln(os.Stderr, "vidora-archive: kind must be database or archive")
		os.Exit(exitUsage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, encryptFailMsg)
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
