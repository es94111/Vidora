// Package tunnel backs the Cloudflare Tunnel integration: Vidora runs
// cloudflared as a supervised child process for a remotely-managed
// tunnel, so this instance appears as one replica of the tunnel for as
// long as — and only as long as — the service itself is healthy.
//
// The shape mirrors the MEGA S4 integration (internal/megas4):
//   - Settings live in one settings row (tunnel_settings, id = 1, JSON
//     payload) written only through updateSettings under a mutex.
//   - The tunnel token is a secret. It is sealed with the deployment
//     key before it touches the database and never leaves the server in
//     a response; reads report only whether one is stored. The token is
//     handed to cloudflared through its TUNNEL_TOKEN environment
//     variable, never as a command-line argument, so it shows up in
//     neither the process list nor any log line Vidora writes.
//   - Unlike the storage backend, settings edits apply immediately:
//     Update pokes the supervisor, which starts or stops cloudflared
//     without a restart.
package tunnel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/db"
)

// SecretLabel names the sealed token blob for the cipher binding.
const SecretLabel = "cloudflare-tunnel-token"

// InvalidError reports a settings value the administrator must fix; the
// admin routes map it to a 400.
type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &InvalidError{Message: fmt.Sprintf(format, args...)}
}

// settings is the tunnel_settings payload. Token holds the sealed
// tunnel token, never the plaintext.
type settings struct {
	Enabled   bool   `json:"enabled"`
	Token     string `json:"token"`
	UpdatedAt string `json:"updated_at"`
}

// Status is what GET /api/admin/tunnel reports. It deliberately has no
// token field: HasToken is the only trace of the stored token. State
// and LastError come from the supervisor (see supervisor.go); before a
// supervisor is attached they report "disabled"/"stopped" from the
// stored Enabled flag alone.
type Status struct {
	Enabled    bool   `json:"enabled"`
	HasToken   bool   `json:"has_token"`
	Configured bool   `json:"configured"`
	State      string `json:"state"`
	LastError  string `json:"last_error"`
	UpdatedAt  string `json:"updated_at"`
}

// Update is one settings edit. An empty Token keeps the stored token.
type Update struct {
	Enabled bool
	Token   string
}

// Config is the supervisor's view of the settings row: whether the
// tunnel should run, and the plaintext token to run it with. The token
// exists only in memory, only on its way to the child process env.
type Config struct {
	Enabled bool
	Token   string
}

// Service owns the tunnel settings row and, once attached, the
// supervisor that acts on it.
type Service struct {
	Handle *sql.DB
	// ConfigDB optionally isolates supervisor reads from administrator operations.
	ConfigDB *sql.DB
	// Seal and Open encrypt the tunnel token with the deployment key.
	// Both are required: the token is stored sealed or not at all.
	Seal func(plain string) (string, error)
	Open func(ciphertext string) (string, error)
	Now  func() time.Time

	// settingsMu 保證每一輪 read-modify-write 都是臨界區（比照
	// megas4）：所有寫入者都要經 updateSettings。
	settingsMu sync.Mutex

	// supervisor, when attached, receives a poke after every settings
	// edit and reports the live state back into Get.
	supervisorMu sync.Mutex
	supervisor   *Supervisor
}

// New builds a service over the management database.
func New(handle *sql.DB, seal, open func(string) (string, error)) *Service {
	return &Service{Handle: handle, Seal: seal, Open: open, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now().UTC()
}

type settingsReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// readSettings reads the single settings row, or an empty payload before
// the first save.
func readSettings(ctx context.Context, handle settingsReader) (settings, error) {
	var payload string
	err := handle.QueryRowContext(ctx,
		"SELECT payload FROM tunnel_settings WHERE id = 1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return settings{}, nil
	}
	if err != nil {
		return settings{}, err
	}
	var stored settings
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return settings{}, err
	}
	return stored, nil
}

func (s *Service) saveSettings(ctx context.Context, stored settings) error {
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = s.Handle.ExecContext(ctx,
		"INSERT INTO tunnel_settings(id, payload, updated_at) VALUES(1, ?, ?) "+
			"ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at",
		string(encoded), s.now().Format(time.RFC3339))
	return err
}

// updateSettings runs one read-modify-write cycle on the single settings
// row under settingsMu (比照 megas4.updateSettings).
func (s *Service) updateSettings(ctx context.Context, mutate func(*settings) error) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	stored, err := readSettings(ctx, s.Handle)
	if err != nil {
		return err
	}
	if err := mutate(&stored); err != nil {
		return err
	}
	return s.saveSettings(ctx, stored)
}

// AttachSupervisor wires the supervisor that Get reports state from and
// Update pokes after each edit. main.go calls it once both exist.
func (s *Service) AttachSupervisor(sup *Supervisor) {
	s.supervisorMu.Lock()
	defer s.supervisorMu.Unlock()
	s.supervisor = sup
}

func (s *Service) attachedSupervisor() *Supervisor {
	s.supervisorMu.Lock()
	defer s.supervisorMu.Unlock()
	return s.supervisor
}

func (s *Service) readConfigSettings(ctx context.Context) (settings, error) {
	if s.ConfigDB == nil {
		return readSettings(ctx, s.Handle)
	}
	if !db.IsPostgres(s.ConfigDB) {
		return readSettings(ctx, s.ConfigDB)
	}
	tx, err := s.ConfigDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return settings{}, err
	}
	defer tx.Rollback()
	return readSettings(ctx, tx)
}

// Config loads the supervisor's view of the settings: enabled, plus the
// token opened from its sealed form. A disabled row never opens the
// token, so a stopped tunnel cannot leak it into a child env by accident.
func (s *Service) Config(ctx context.Context) (Config, error) {
	stored, err := s.readConfigSettings(ctx)
	if err != nil {
		return Config{}, err
	}
	if !stored.Enabled {
		return Config{Enabled: false}, nil
	}
	if stored.Token == "" {
		return Config{Enabled: true}, nil
	}
	if s.Open == nil {
		return Config{}, errors.New("tunnel: open function is not configured")
	}
	token, err := s.Open(stored.Token)
	if err != nil {
		return Config{}, fmt.Errorf("無法解密 Cloudflare Tunnel token：%w", err)
	}
	return Config{Enabled: true, Token: token}, nil
}

// Get renders the stored settings plus the supervisor's live state for
// the admin API.
func (s *Service) Get(ctx context.Context) (Status, error) {
	stored, err := readSettings(ctx, s.Handle)
	if err != nil {
		return Status{}, err
	}
	state, lastError := StateDisabled, ""
	if sup := s.attachedSupervisor(); sup != nil {
		state, lastError = sup.State()
	} else if stored.Enabled {
		state = StateStopped
	}
	return Status{
		Enabled:    stored.Enabled,
		HasToken:   stored.Token != "",
		Configured: stored.Token != "",
		State:      state,
		LastError:  lastError,
		UpdatedAt:  stored.UpdatedAt,
	}, nil
}

// Update validates and stores one settings edit, sealing a newly
// supplied token before it is written, then pokes the supervisor so the
// change takes effect without a restart: enabling starts cloudflared
// (once the local health gate passes), disabling stops it.
func (s *Service) Update(ctx context.Context, input Update) (Status, error) {
	sealed := ""
	if strings.TrimSpace(input.Token) != "" {
		if s.Seal == nil {
			return Status{}, errors.New("tunnel: seal function is not configured")
		}
		var err error
		sealed, err = s.Seal(strings.TrimSpace(input.Token))
		if err != nil {
			return Status{}, err
		}
	}
	// The token check runs inside the read-modify-write cycle, before
	// the write (比照 megas4): enabling without an effective token —
	// neither newly supplied nor stored — is rejected with the row left
	// untouched.
	err := s.updateSettings(ctx, func(st *settings) error {
		effective := st.Token
		if sealed != "" {
			effective = sealed
		}
		if input.Enabled && effective == "" {
			return invalid("啟用 Cloudflare Tunnel 前請先填寫 tunnel token。")
		}
		st.Enabled = input.Enabled
		st.Token = effective
		st.UpdatedAt = s.now().Format(time.RFC3339)
		return nil
	})
	if err != nil {
		return Status{}, err
	}
	if sup := s.attachedSupervisor(); sup != nil {
		sup.Refresh(ctx)
	}
	return s.Get(ctx)
}
