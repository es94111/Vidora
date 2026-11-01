package archive

// Settings mirrors backups.DEFAULTS; the registry stores the same shape.
type Settings struct {
	Enabled         bool   `json:"enabled"`
	DailyUTC        string `json:"daily_utc"`
	RetainCount     int    `json:"retain_count"`
	MaxArchiveBytes int64  `json:"max_archive_bytes"`
}

// Defaults is the settings row used until an administrator saves one.
// Automatic backups stay off until they are explicitly enabled.
var Defaults = Settings{Enabled: false, DailyUTC: "03:00", RetainCount: 7, MaxArchiveBytes: HardBytes}

// Timing and file-name constants shared with vidora/restore.py.
const (
	// BarrierTimeout is how long a backup waits for other work to drain.
	BarrierTimeout = 300.0
	// RestoreBarrierTimeout is the shorter bound an online restore uses.
	RestoreBarrierTimeout = 30.0
	// RestoreJournal marks an interrupted restore swap.
	RestoreJournal = ".restore-pending"
)
