// Package store is the Go data layer: migrations plus owner-scoped queries.
//
// It replaces vidora/store.py and vidora/migrations.py for the domains ported so
// far. Queries stay SQL-first on purpose: the Python implementation is the
// contract, and keeping the same SQL is what makes "same test data, same
// result" checkable.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/es94111/vidora/internal/geoip"
)

// Clock is the timestamp source. Python stores ISO-8601 UTC strings with
// microsecond precision, so every timestamp written here matches that format
// byte for byte and mixed Python/Go deployments compare correctly.
type Clock func() time.Time

// Now renders the current time exactly like Python's
// “datetime.now(timezone.utc).isoformat()“.
func Now() string { return FormatTimestamp(time.Now()) }

// FormatTimestamp renders t in the format vidora.migrations._now produces.
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000+00:00")
}

// ParseTimestamp reads the format FormatTimestamp writes.
func ParseTimestamp(raw string) (time.Time, error) {
	return time.Parse("2006-01-02T15:04:05.000000+00:00", raw)
}

// Store is a handle on an open, migrated database.
type Store struct {
	db      *sql.DB
	now     Clock
	locator *geoip.Locator
}

// New wraps an already-open database. The caller keeps ownership of handle.
func New(handle *sql.DB) *Store {
	return &Store{db: handle, now: time.Now}
}

// SetClock replaces the timestamp source; tests use it to make writes
// comparable with a Python fixture.
func (s *Store) SetClock(clock Clock) {
	if clock == nil {
		clock = time.Now
	}
	s.now = clock
}

func (s *Store) timestamp() string { return FormatTimestamp(s.now()) }

// Timestamp renders "now" with the store's clock, for callers that build their
// own statements (account policy, job bookkeeping) but must still be
// byte-comparable with Python's timestamps.
func (s *Store) Timestamp() string { return s.timestamp() }

// DB hands out the underlying handle so a caller can run a transaction that
// spans several domains. The typed methods remain the preferred entry point.
func (s *Store) DB() *sql.DB { return s.db }

// DatabaseHealth distinguishes connectivity from optional database size measurement.
type DatabaseHealth struct {
	Connected bool
	SizeBytes sql.NullInt64
}

// CheckDatabase checks the configured PostgreSQL connection and its current size.
func (s *Store) CheckDatabase(ctx context.Context) DatabaseHealth {
	if err := s.db.PingContext(ctx); err != nil {
		return DatabaseHealth{}
	}
	health := DatabaseHealth{Connected: true}
	if err := s.db.QueryRowContext(ctx, "SELECT pg_database_size(current_database())").Scan(&health.SizeBytes); err != nil {
		health.SizeBytes = sql.NullInt64{}
	}
	return health
}

// SetLocator installs the IP-location resolver used by the device list. It is
// opt-in so tests and offline runs never reach out to a geolocation provider:
// without one, devices report an empty location, which is the same payload
// geoip produces for "unknown".
func (s *Store) SetLocator(locator *geoip.Locator) {
	s.locator = locator
}

// ErrNotFound reports a row that does not exist, or exists outside the caller's
// owner scope. The two cases are deliberately indistinguishable, mirroring
// vidora.store's owner scoping: a foreign id must look absent, not forbidden.
var ErrNotFound = errors.New("not found")

// tx runs fn inside a write transaction and rolls back on any error.
//
// Every mutating method goes through here because the Python contract requires
// the write *and* its bookkeeping (folder touch, revision bump, revision row) to
// commit or fail together.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	transaction, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(transaction); err != nil {
		_ = transaction.Rollback()
		return err
	}
	return transaction.Commit()
}

// Transaction runs fn in a write transaction. It is the exported form of tx for
// packages that own their statements (account policy, job bookkeeping).
//
// The database handle is opened with a single connection, so a deferred
// BEGIN still excludes concurrent writers exactly like Python's BEGIN
// IMMEDIATE.
func (s *Store) Transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.tx(ctx, fn)
}

// query runs a read-only statement and passes each row to scan.
func (s *Store) query(ctx context.Context, statement string, args []any, scan func(*sql.Rows) error) error {
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// boolInt converts a Go bool to the 0/1 the schema stores.
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// wrapNotFound turns sql.ErrNoRows into ErrNotFound so callers never have to
// distinguish "missing" from "foreign" by hand.
func wrapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// ConflictError reports an optimistic-concurrency mismatch. Python raises
// LibraryConflict, SubtitleLayoutConflict and ValueError variants; the Go API
// keeps one type with a reason so the HTTP layer can map them uniformly.
type ConflictError struct {
	Reason string
}

func (e *ConflictError) Error() string { return e.Reason }

// ValidationError reports input the Python implementation would reject with
// ValueError. The message is the user-facing text.
type ValidationError struct {
	Reason string
}

func (e *ValidationError) Error() string { return e.Reason }

func validationf(format string, args ...any) error {
	return &ValidationError{Reason: fmt.Sprintf(format, args...)}
}
