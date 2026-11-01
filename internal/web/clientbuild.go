package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ClientBuild is the public, process-stable build identity served to browsers.
// It mirrors updates.client_build() in vidora/updates.py.
type ClientBuild struct {
	Version     string `json:"version"`
	BuildCommit string `json:"build_commit"`
	Revision    string `json:"revision"`
}

// ComputeClientBuild hashes the version, commit and every top-level HTML, JS
// and CSS asset, so a deployment can tell browsers exactly which static bundle
// is live. Directory entries are visited in sorted name order.
func ComputeClientBuild(staticDir, version, commit string) (ClientBuild, error) {
	digest := sha256.New()
	digest.Write([]byte(version + "\x00" + commit))
	entries, err := os.ReadDir(staticDir)
	if err != nil {
		return ClientBuild{}, fmt.Errorf("無法讀取靜態檔案目錄 %q：%w", staticDir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		switch filepath.Ext(name) {
		case ".html", ".js", ".css":
		default:
			continue
		}
		info, err := os.Lstat(filepath.Join(staticDir, name))
		if err != nil {
			return ClientBuild{}, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		body, err := os.ReadFile(filepath.Join(staticDir, name))
		if err != nil {
			return ClientBuild{}, err
		}
		digest.Write([]byte(name))
		digest.Write([]byte{0})
		digest.Write(body)
	}
	return ClientBuild{
		Version:     version,
		BuildCommit: commit,
		Revision:    hex.EncodeToString(digest.Sum(nil)),
	}, nil
}
