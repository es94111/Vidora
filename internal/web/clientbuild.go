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

// clientFile is one fingerprint input: a stable path relative to the static
// root plus the resolved file to read.
type clientFile struct {
	name          string
	resolved      string
	manifestAsset bool
}

// ComputeClientBuild hashes the version, the commit, the frontend page
// selection and every current-version HTML, JS and CSS asset, so a deployment
// can tell browsers exactly which static bundle is live. Besides the legacy
// top-level files this covers the published Vue shells and everything the
// Vite manifest reaches — entries, shared chunks, lazy chunks, styles and
// assets — with stable relative paths, sorted and de-duplicated. Historical
// chunks outside the current manifest stay out of the fingerprint. Files are
// hashed raw, placeholders unreplaced; directory entries are visited in sorted
// name order.
//
// The optional page keys are the validated VIDORA_FRONTEND_PAGES values; an
// empty selection keeps the digest byte-identical to the legacy contract.
func ComputeClientBuild(staticDir, version, commit string, pages ...string) (ClientBuild, error) {
	build, _, err := computeClientBuild(staticDir, version, commit, pages)
	return build, err
}

func computeClientBuild(staticDir, version, commit string, pages []string) (ClientBuild, []clientFile, error) {
	selection, err := canonicalPageSelection(pages)
	if err != nil {
		return ClientBuild{}, nil, err
	}
	digest := sha256.New()
	digest.Write([]byte(version + "\x00" + commit))
	if selection != "" {
		digest.Write([]byte{0})
		digest.Write([]byte(selection))
	}
	entries, err := os.ReadDir(staticDir)
	if err != nil {
		return ClientBuild{}, nil, fmt.Errorf("無法讀取靜態檔案目錄 %q：%w", staticDir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	files := make([]clientFile, 0, len(names))
	for _, name := range names {
		switch filepath.Ext(name) {
		case ".html", ".js", ".css":
		default:
			continue
		}
		info, err := os.Lstat(filepath.Join(staticDir, name))
		if err != nil {
			return ClientBuild{}, nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		files = append(files, clientFile{name: name, resolved: filepath.Join(staticDir, name)})
	}
	vueFiles, err := vueFingerprintFiles(staticDir)
	if err != nil {
		return ClientBuild{}, nil, err
	}
	files = append(files, vueFiles...)
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	previous := ""
	for _, file := range files {
		if file.name == previous {
			continue
		}
		previous = file.name
		body, err := os.ReadFile(file.resolved)
		if err != nil {
			return ClientBuild{}, nil, err
		}
		digest.Write([]byte(file.name))
		digest.Write([]byte{0})
		digest.Write(body)
	}
	return ClientBuild{
		Version:     version,
		BuildCommit: commit,
		Revision:    hex.EncodeToString(digest.Sum(nil)),
	}, vueFiles, nil
}
