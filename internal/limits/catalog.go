package limits

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed seed.json
var seedDocument []byte

// Seed is the factory-default document the server writes when the catalog file
// does not exist yet. It is a structured resource, not code: operators edit the
// written file (or the administrator interface) from then on.
func Seed() []byte {
	return append([]byte(nil), seedDocument...)
}

// FileName is the catalog's name inside the data directory.
const FileName = "ai-model-limits.json"

// EnvFile overrides the catalog path outright.
const EnvFile = "VIDORA_AI_MODEL_LIMITS_FILE"

// DefaultPath resolves where the catalog lives: the environment override,
// then the data directory, then ./data for a deployment without one.
func DefaultPath(getenv func(string) string, dataDir string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if value := strings.TrimFunc(getenv(EnvFile), func(r rune) bool { return r == ' ' || r == '\t' }); value != "" {
		return value
	}
	if dataDir != "" {
		return filepath.Join(dataDir, FileName)
	}
	return filepath.Join("data", FileName)
}

// Catalog owns one catalog file: it re-reads the file when the file changes,
// keeps the last good document through a broken edit, and writes validated
// documents back atomically.
type Catalog struct {
	Path string

	mu      sync.Mutex
	current *Document
	modTime int64
	size    int64
	// loadError is the failure behind the most recent reload attempt, shown
	// by the administrator interface while the last good document keeps
	// resolving.
	loadError error
	// seedWritten records that this process created the file from the seed.
	seedWritten bool
}

// New builds a catalog over one path.
func New(path string) *Catalog { return &Catalog{Path: path} }

// Ensure writes the seed document when the file is missing, so a fresh
// deployment starts from the documented figures instead of an empty catalog.
func (c *Catalog) Ensure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := os.Stat(c.Path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	document, err := Parse(string(seedDocument))
	if err != nil {
		return fmt.Errorf("內建限額目錄範本格式不正確：%w", err)
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	if err := writeAtomic(c.Path, seedDocument); err != nil {
		return err
	}
	c.current = document
	c.seedWritten = true
	c.loadError = nil
	return nil
}

// Document returns the current document, reloading it when the file changed.
// A file that fails to parse keeps the last good document and reports the
// failure alongside it.
func (c *Catalog) Document() (*Document, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot()
}

func (c *Catalog) snapshot() (*Document, error) {
	info, err := os.Stat(c.Path)
	if err != nil {
		if os.IsNotExist(err) && c.current != nil {
			c.loadError = err
			return c.current, nil
		}
		c.loadError = err
		return c.current, fmt.Errorf("讀不到限額目錄檔案：%w", err)
	}
	changed := c.current == nil || info.ModTime().UnixNano() != c.modTime || info.Size() != c.size
	if !changed {
		return c.current, c.loadError
	}
	data, err := os.ReadFile(c.Path)
	if err != nil {
		c.loadError = err
		return c.current, fmt.Errorf("讀不到限額目錄檔案：%w", err)
	}
	document, err := Parse(string(data))
	c.modTime, c.size = info.ModTime().UnixNano(), info.Size()
	if err != nil {
		c.loadError = err
		if c.current != nil {
			return c.current, c.loadError
		}
		return nil, c.loadError
	}
	c.current, c.loadError = document, nil
	return document, nil
}

// Save validates and persists a replacement document, then resolves with it
// immediately.
func (c *Catalog) Save(document *Document) error {
	data, err := Marshal(document)
	if err != nil {
		return err
	}
	if _, err := Parse(string(data)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	if err := writeAtomic(c.Path, data); err != nil {
		return err
	}
	c.seedWritten = false
	c.loadError = nil
	// Drop the cache so the next snapshot re-stats the written file.
	c.current, c.modTime, c.size = nil, 0, 0
	_, err = c.snapshot()
	return err
}

// HasTier reports whether a "provider:tier" reference exists in the current
// document. A broken or missing document answers false with its error so the
// caller can decide whether saving should depend on it.
func (c *Catalog) HasTier(reference string) (bool, error) {
	document, err := c.Document()
	if err != nil {
		return false, err
	}
	if document == nil {
		return false, nil
	}
	providerID, tierID, ok := SplitTier(reference)
	if !ok {
		return false, nil
	}
	for _, provider := range document.Providers {
		if provider.ID != providerID {
			continue
		}
		for _, tier := range provider.Tiers {
			if tier.ID == tierID {
				return true, nil
			}
		}
		return false, nil
	}
	return false, nil
}

// Resolve maps one service (model name, kind and "provider:tier" reference) to
// the figures its tier publishes. Found is false when no entry matches, so the
// caller keeps the service's manual values instead.
func (c *Catalog) Resolve(model, kind, reference string) Entry {
	providerID, tierID, ok := SplitTier(reference)
	if !ok {
		return Entry{}
	}
	document, err := c.Document()
	if err != nil || document == nil {
		return Entry{}
	}
	for _, provider := range document.Providers {
		if provider.ID != providerID {
			continue
		}
		tierFound := false
		for _, tier := range provider.Tiers {
			if tier.ID == tierID {
				tierFound = true
				break
			}
		}
		if !tierFound {
			return Entry{}
		}
		matched, found := findModel(provider.Models, model, kind)
		if !found {
			return Entry{}
		}
		limitsEntry, published := matched.Limits[tierID]
		if !published {
			return Entry{}
		}
		note := matched.Note
		if limitsEntry.Note != "" {
			if note != "" {
				note += " "
			}
			note += limitsEntry.Note
		}
		return Entry{
			Found:   true,
			Limits:  limitsEntry,
			ModelID: matched.ID,
			Model:   matched.Name,
			Note:    note,
		}
	}
	return Entry{}
}

// Path info for the administrator interface.
type Status struct {
	Path        string `json:"path"`
	SeedWritten bool   `json:"seed_written"`
	Error       string `json:"error,omitempty"`
}

// Status reports where the catalog lives and whether the last load succeeded.
func (c *Catalog) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := Status{Path: c.Path, SeedWritten: c.seedWritten}
	if c.loadError != nil {
		status.Error = c.loadError.Error()
	}
	return status
}

// writeAtomic replaces the file in one rename so a reader never sees a
// half-written document.
func writeAtomic(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".ai-model-limits-*.json")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
