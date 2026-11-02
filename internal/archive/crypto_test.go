package archive

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// fixture was captured from the Python implementation during the port and is
// frozen from v1.46.0 on. Every expected value in it is real output, so a drift
// here is a real incompatibility, not a stale expectation.
type fixture struct {
	Crypto struct {
		Key        string `json:"key"`
		Salt       string `json:"salt"`
		Nonce      string `json:"nonce"`
		Magic      string `json:"magic"`
		Legacy     string `json:"legacy_magic"`
		HeaderSize int    `json:"header_size"`
		Chunk      int    `json:"chunk"`
		Cases      map[string]struct {
			Ciphertext string `json:"ciphertext"`
			Plaintext  string `json:"plaintext"`
			Size       int    `json:"size"`
			Python     struct {
				Plaintext string `json:"plaintext"`
				Error     string `json:"error"`
			} `json:"python"`
		} `json:"cases"`
	} `json:"crypto"`
	SafeNames map[string]struct {
		Value string `json:"value"`
		Error string `json:"error"`
	} `json:"safe_names"`
	Messages struct {
		Busy  string `json:"busy"`
		Human map[string]string
		Limit map[string]string
	} `json:"messages"`
	Limits struct {
		Chunk                int            `json:"chunk"`
		MaxFiles             int            `json:"max_files"`
		HardBytes            int64          `json:"hard_bytes"`
		Defaults             map[string]any `json:"defaults"`
		BarrierTimeout       float64        `json:"barrier_timeout"`
		RestoreJournal       string         `json:"restore_journal"`
		RestoreBarrierTimout float64        `json:"restore_barrier_timeout"`
	} `json:"limits"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "archive.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var parsed fixture
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return parsed
}

func mustHex(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := hex.DecodeString(value)
	if err != nil {
		t.Fatalf("decode hex %q: %v", value, err)
	}
	return decoded
}

func mustBase64(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	return decoded
}

func writeTemp(t *testing.T, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.bin")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	return path
}

func TestConstantsMatchPython(t *testing.T) {
	data := loadFixture(t)
	if got := hex.EncodeToString([]byte(magic)); got != data.Crypto.Magic {
		t.Errorf("magic = %s, want %s", got, data.Crypto.Magic)
	}
	if got := hex.EncodeToString([]byte(legacyMagic)); got != data.Crypto.Legacy {
		t.Errorf("legacy magic = %s, want %s", got, data.Crypto.Legacy)
	}
	if headerLen != data.Crypto.HeaderSize {
		t.Errorf("headerLen = %d, want %d", headerLen, data.Crypto.HeaderSize)
	}
	if Chunk != data.Crypto.Chunk || Chunk != data.Limits.Chunk {
		t.Errorf("Chunk = %d, want %d", Chunk, data.Crypto.Chunk)
	}
	if MaxFiles != data.Limits.MaxFiles {
		t.Errorf("MaxFiles = %d, want %d", MaxFiles, data.Limits.MaxFiles)
	}
	if HardBytes != data.Limits.HardBytes {
		t.Errorf("HardBytes = %d, want %d", HardBytes, data.Limits.HardBytes)
	}
	if ManifestFormat != 2 || DatabaseEncryption != "sqlcipher4" {
		t.Errorf("manifest constants drifted")
	}
	if Defaults.RetainCount != int(data.Limits.Defaults["retain_count"].(float64)) ||
		Defaults.DailyUTC != data.Limits.Defaults["daily_utc"] ||
		Defaults.Enabled != data.Limits.Defaults["enabled"] ||
		Defaults.MaxArchiveBytes != int64(data.Limits.Defaults["max_archive_bytes"].(float64)) {
		t.Errorf("defaults = %+v, want %+v", Defaults, data.Limits.Defaults)
	}
	if BarrierTimeout != data.Limits.BarrierTimeout {
		t.Errorf("BarrierTimeout = %v, want %v", BarrierTimeout, data.Limits.BarrierTimeout)
	}
	if RestoreJournal != data.Limits.RestoreJournal {
		t.Errorf("RestoreJournal = %q, want %q", RestoreJournal, data.Limits.RestoreJournal)
	}
	if RestoreBarrierTimeout != data.Limits.RestoreBarrierTimout {
		t.Errorf("RestoreBarrierTimeout = %v, want %v", RestoreBarrierTimeout, data.Limits.RestoreBarrierTimout)
	}
}

// TestPythonCiphertextUnchanged pins the exact bytes the writer emits. If this
// fails, Python can no longer read Go-written backups.
func TestPythonCiphertextUnchanged(t *testing.T) {
	data := loadFixture(t)
	key := mustHex(t, data.Crypto.Key)
	salt := mustHex(t, data.Crypto.Salt)
	nonce := mustHex(t, data.Crypto.Nonce)
	for _, name := range []string{"v3-single", "v3-empty"} {
		t.Run(name, func(t *testing.T) {
			c := data.Crypto.Cases[name]
			var buffer bytes.Buffer
			writer, err := NewWriter(&buffer, key, salt, nonce)
			if err != nil {
				t.Fatalf("new writer: %v", err)
			}
			plaintext := mustBase64(t, c.Plaintext)
			if len(plaintext) > 0 {
				if _, err := writer.Write(plaintext); err != nil {
					t.Fatalf("write: %v", err)
				}
			}
			if err := writer.Finish(); err != nil {
				t.Fatalf("finish: %v", err)
			}
			want := mustBase64(t, c.Ciphertext)
			if !bytes.Equal(buffer.Bytes(), want) {
				t.Fatalf("ciphertext = %x, want %x", buffer.Bytes(), want)
			}
		})
	}
}

// TestReadsPythonArchives checks the reading direction: every recorded case must
// either yield the recorded plaintext or be refused with the same message.
func TestReadsPythonArchives(t *testing.T) {
	data := loadFixture(t)
	key := mustHex(t, data.Crypto.Key)
	for name, c := range data.Crypto.Cases {
		t.Run(name, func(t *testing.T) {
			path := writeTemp(t, mustBase64(t, c.Ciphertext))
			reader, err := Open(path, key, HardBytes)
			if c.Python.Error != "" {
				if err == nil {
					reader.Close()
					t.Fatalf("open succeeded, want error %q", c.Python.Error)
				}
				if err.Error() != c.Python.Error {
					t.Fatalf("error = %q, want %q", err.Error(), c.Python.Error)
				}
				return
			}
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer reader.Close()
			got, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			want := mustBase64(t, c.Python.Plaintext)
			if !bytes.Equal(got, want) {
				t.Fatalf("plaintext = %x, want %x", got, want)
			}
		})
	}
}

func TestWrongKeyIsRefused(t *testing.T) {
	data := loadFixture(t)
	path := writeTemp(t, mustBase64(t, data.Crypto.Cases["v3-single"].Ciphertext))
	key := mustHex(t, data.Crypto.Key)
	key[0] ^= 0xFF
	if _, err := Open(path, key, HardBytes); !errors.Is(err, ErrAuth) {
		t.Fatalf("error = %v, want ErrAuth", err)
	}
}

func TestMultiFrameRoundTrip(t *testing.T) {
	data := loadFixture(t)
	key := mustHex(t, data.Crypto.Key)
	salt := mustHex(t, data.Crypto.Salt)
	nonce := mustHex(t, data.Crypto.Nonce)
	plaintext := make([]byte, 2*Chunk+17)
	rand.New(rand.NewSource(7)).Read(plaintext)
	path := filepath.Join(t.TempDir(), "archive.bin")
	writer, err := CreateFileWith(path, key, salt, nonce)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for offset := 0; offset < len(plaintext); offset += 333 {
		end := min(offset+333, len(plaintext))
		if _, err := writer.Write(plaintext[offset:end]); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if err := writer.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	// Three data frames plus the terminator frame: each costs 4 + 16 overhead.
	want := int64(headerLen + len(plaintext) + 4*(4+tagLen))
	if info.Size() != want {
		t.Errorf("size = %d, want %d", info.Size(), want)
	}
	format, err := Describe(path)
	if err != nil || format != "v3" {
		t.Fatalf("describe = %q, %v", format, err)
	}
	reader, err := Open(path, key, HardBytes)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatal("round trip changed the payload")
	}
}

func TestOpenRejectsOversizeFile(t *testing.T) {
	data := loadFixture(t)
	path := writeTemp(t, mustBase64(t, data.Crypto.Cases["v3-single"].Ciphertext))
	key := mustHex(t, data.Crypto.Key)
	if _, err := Open(path, key, 16); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("error = %v, want ErrTooLarge", err)
	}
}

func TestAbortRemovesPartialArchive(t *testing.T) {
	data := loadFixture(t)
	key := mustHex(t, data.Crypto.Key)
	path := filepath.Join(t.TempDir(), "partial.bin")
	writer, err := CreateFile(path, key)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := writer.Write([]byte("partial")); err != nil {
		t.Fatalf("write: %v", err)
	}
	writer.Abort()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("partial archive still present: %v", err)
	}
}

func TestSafeNameMatchesPython(t *testing.T) {
	data := loadFixture(t)
	for name, want := range data.SafeNames {
		got, err := SafeName(name)
		if want.Error != "" {
			if err == nil {
				t.Errorf("SafeName(%q) = %q, want error %q", name, got, want.Error)
				continue
			}
			if err.Error() != want.Error {
				t.Errorf("SafeName(%q) error = %q, want %q", name, err.Error(), want.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("SafeName(%q) error = %v, want %q", name, err, want.Value)
			continue
		}
		if got != want.Value {
			t.Errorf("SafeName(%q) = %q, want %q", name, got, want.Value)
		}
	}
}

func TestHumanMatchesPython(t *testing.T) {
	data := loadFixture(t)
	for raw, want := range data.Messages.Human {
		var value int64
		if _, err := fmt.Sscanf(raw, "%d", &value); err != nil {
			t.Fatalf("bad fixture key %q", raw)
		}
		if got := human(value); got != want {
			t.Errorf("human(%d) = %q, want %q", value, got, want)
		}
	}
	for raw, want := range data.Messages.Limit {
		var value int64
		if _, err := fmt.Sscanf(raw, "%d", &value); err != nil {
			t.Fatalf("bad fixture key %q", raw)
		}
		if got := LimitMessage(value); got != want {
			t.Errorf("LimitMessage(%d) = %q, want %q", value, got, want)
		}
	}
}
