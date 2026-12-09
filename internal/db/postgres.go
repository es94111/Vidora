package db

import (
	"context"
	"crypto/tls"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	sqlite3 "github.com/mutecomm/go-sqlcipher/v4"
)

// OpenPostgres connects to the application database without including credentials
// or connection parameters in errors. Production deployments use verify-full.
func OpenPostgres(ctx context.Context, dsn string) (*sql.DB, error) {
	conf, err := postgresConfig(dsn)
	if err != nil {
		return nil, err
	}
	handle := sql.OpenDB(postgresConnector{stdlib.GetConnector(*conf)})
	// Keep the application's existing single-writer read/modify/write boundary
	// within an instance. Explicit write transactions also serialize across
	// instances so shared quota and queue checks keep the same semantics.
	handle.SetMaxOpenConns(1)
	if err := handle.PingContext(ctx); err != nil {
		handle.Close()
		return nil, errors.New("PostgreSQL connection failed; check the address, credentials and TLS configuration")
	}
	return handle, nil
}

// OpenPostgresProbe builds a separate, lazy pool for read-only health and
// configuration queries. A busy application connection cannot block it,
// and failure to establish a probe connection does not delay boot.
func OpenPostgresProbe(dsn string) (*sql.DB, error) {
	conf, err := postgresConfig(dsn)
	if err != nil {
		return nil, err
	}
	handle := sql.OpenDB(postgresConnector{stdlib.GetConnector(*conf)})
	handle.SetMaxOpenConns(1)
	return handle, nil
}

// ConnectPostgres gives the offline importer native transaction and COPY APIs.
func ConnectPostgres(ctx context.Context, dsn string) (*pgx.Conn, error) {
	conf, err := postgresConfig(dsn)
	if err != nil {
		return nil, err
	}
	conn, err := pgx.ConnectConfig(ctx, conf)
	if err != nil {
		return nil, errors.New("PostgreSQL connection failed; check the address, credentials and TLS configuration")
	}
	return conn, nil
}

func postgresConfig(dsn string) (*pgx.ConnConfig, error) {
	if !strings.HasPrefix(dsn, "postgresql://") && !strings.HasPrefix(dsn, "postgres://") {
		return nil, errors.New("VIDORA_DATABASE_URL must be a PostgreSQL connection URL")
	}
	conf, err := pgx.ParseConfig(dsn)
	if err != nil || conf.Database == "" {
		return nil, errors.New("VIDORA_DATABASE_URL is invalid or has no database name")
	}
	conf.RuntimeParams["timezone"] = "UTC"
	conf.RuntimeParams["search_path"] = "public"
	conf.RuntimeParams["standard_conforming_strings"] = "on"
	applySupabaseDefaults(dsn, conf)
	return conf, nil
}

// normalizeHost lowercases a hostname and strips one terminal DNS root
// dot, so the absolute-FQDN form "db.<ref>.supabase.co." matches the same
// suffix checks as "db.<ref>.supabase.co". Without this, a trailing dot
// would silently skip the Supabase TLS defaults below and leave the
// connection on pgx's unverified prefer mode.
func normalizeHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// isSupabaseHost reports whether host is a Supabase endpoint: a project
// direct host (*.supabase.co) or a Supavisor pooler host
// (*.pooler.supabase.com). The leading dot in the suffix checks keeps
// lookalike names such as "evilsupabase.co" from matching.
func isSupabaseHost(host string) bool {
	host = normalizeHost(host)
	return host == "supabase.co" || strings.HasSuffix(host, ".supabase.co") ||
		host == "pooler.supabase.com" || strings.HasSuffix(host, ".pooler.supabase.com")
}

func isSupabasePoolerHost(host string) bool {
	host = normalizeHost(host)
	return host == "pooler.supabase.com" || strings.HasSuffix(host, ".pooler.supabase.com")
}

// dsnHasParam reports whether the query string of a URL DSN explicitly sets
// the named parameter. Keys are compared per &-separated pair (after percent
// decoding) so a value that merely contains the name does not count.
func dsnHasParam(dsn, name string) bool {
	query := dsn
	if i := strings.Index(query, "?"); i >= 0 {
		query = query[i+1:]
	} else {
		return false
	}
	if i := strings.Index(query, "#"); i >= 0 {
		query = query[:i]
	}
	for _, pair := range strings.Split(query, "&") {
		key, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		if key == name {
			return true
		}
	}
	return false
}

// applySupabaseDefaults adapts a parsed config for Supabase's hosted
// Postgres endpoints. Non-Supabase hosts keep pgx defaults untouched, and an
// explicit sslmode or default_query_exec_mode in the DSN always wins.
func applySupabaseDefaults(dsn string, conf *pgx.ConnConfig) {
	if !isSupabaseHost(conf.Host) {
		return
	}
	// pgx defaults to sslmode=prefer, which neither verifies the server
	// certificate nor refuses a plaintext fallback. Supabase serves public
	// CA certificates and requires TLS, so when the DSN does not say
	// otherwise require verified TLS at the same level as verify-full and
	// drop the plaintext fallback pgx added for prefer mode.
	//
	// Adjust the TLS config pgx parsed in place instead of replacing it:
	// the DSN may carry sslrootcert/sslcert/sslkey (for example a project
	// CA bundle), and pgx has already loaded those into RootCAs and
	// Certificates. Swapping in a fresh tls.Config would silently discard
	// them and break exactly the deployments that verify against a
	// non-system CA.
	if !dsnHasParam(dsn, "sslmode") {
		if conf.TLSConfig == nil {
			conf.TLSConfig = &tls.Config{}
		}
		conf.TLSConfig.InsecureSkipVerify = false
		// pgx pre-fills ServerName with the DSN host verbatim, terminal dot
		// included; normalize whatever is there (or the host, when empty)
		// so SNI and certificate verification use the canonical name.
		serverName := conf.TLSConfig.ServerName
		if serverName == "" {
			serverName = conf.Host
		}
		conf.TLSConfig.ServerName = normalizeHost(serverName)
		if conf.TLSConfig.MinVersion < tls.VersionTLS12 {
			conf.TLSConfig.MinVersion = tls.VersionTLS12
		}
		conf.Fallbacks = nil
	}
	// The transaction pooler (port 6543) routes each transaction to a
	// different server connection, so server-side prepared statements cannot
	// survive between queries. Use the simple protocol unless the DSN picks
	// an exec mode itself. Session pooler and direct connections keep the
	// pgx default.
	if isSupabasePoolerHost(conf.Host) && conf.Port == 6543 &&
		!dsnHasParam(dsn, "default_query_exec_mode") {
		conf.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
}

// IsPostgres reports which dialect the shared application handle uses.
func IsPostgres(handle *sql.DB) bool {
	_, ok := handle.Driver().(postgresDriver)
	return ok
}

// TxLock is per database. It serializes schema changes, imports and explicit
// application writes and is released by commit, rollback or connection loss.
const TxLock = "SELECT pg_advisory_xact_lock(187347901, 1901)"

type postgresConnector struct{ driver.Connector }

func (c postgresConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, PostgresError(err)
	}
	return postgresConn{conn.(*stdlib.Conn)}, nil
}

func (c postgresConnector) Driver() driver.Driver { return postgresDriver{} }

// sql.OpenDB uses Connect exclusively. The driver identifies PostgreSQL to
// code that also accepts the original *sql.DB for SQLite and offline tools.
type postgresDriver struct{}

func (postgresDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use OpenPostgres to connect")
}

type postgresConn struct{ *stdlib.Conn }

func (c postgresConn) CheckNamedValue(value *driver.NamedValue) error {
	converted, err := driver.DefaultParameterConverter.ConvertValue(value.Value)
	if err != nil {
		return PostgresError(err)
	}
	if text, ok := converted.(string); ok {
		converted = EncodePostgresText(text)
	}
	value.Value = converted
	return nil
}

func (c postgresConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		return nil, PostgresError(err)
	}
	if !opts.ReadOnly {
		if _, err := c.Conn.ExecContext(ctx, TxLock, nil); err != nil {
			_ = tx.Rollback()
			return nil, PostgresError(err)
		}
	}
	return postgresTx{tx}, nil
}

func (c postgresConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.ExecContext(ctx, postgresBinds(query), args)
	return result, PostgresError(err)
}

func (c postgresConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.QueryContext(ctx, postgresBinds(query), args)
	if err != nil {
		return nil, PostgresError(err)
	}
	return postgresRows{rows}, nil
}

func (c postgresConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.Conn.PrepareContext(ctx, postgresBinds(query))
	if err != nil {
		return nil, PostgresError(err)
	}
	return postgresStmt{stmt}, nil
}

func (c postgresConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

type postgresTx struct{ driver.Tx }

func (t postgresTx) Commit() error   { return PostgresError(t.Tx.Commit()) }
func (t postgresTx) Rollback() error { return PostgresError(t.Tx.Rollback()) }

type postgresRows struct{ driver.Rows }

func (r postgresRows) Next(values []driver.Value) error {
	if err := r.Rows.Next(values); err != nil {
		return PostgresError(err)
	}
	for i, value := range values {
		if text, ok := value.(string); ok {
			values[i] = DecodePostgresText(text)
		}
	}
	return nil
}

func (r postgresRows) Close() error { return PostgresError(r.Rows.Close()) }

type postgresStmt struct{ driver.Stmt }

func (s postgresStmt) Exec(args []driver.Value) (driver.Result, error) {
	result, err := s.Stmt.Exec(args)
	return result, PostgresError(err)
}

func (s postgresStmt) Query(args []driver.Value) (driver.Rows, error) {
	rows, err := s.Stmt.Query(args)
	if err != nil {
		return nil, PostgresError(err)
	}
	return postgresRows{rows}, nil
}

func (s postgresStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	result, err := s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	return result, PostgresError(err)
}

func (s postgresStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		return nil, PostgresError(err)
	}
	return postgresRows{rows}, nil
}

// PostgresError omits Detail, Hint and bound-value encoding errors, which
// may contain whole rows, credentials, or other private application data.
func PostgresError(err error) error {
	if err == nil || errors.Is(err, driver.ErrBadConn) || errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		message := "database operation failed"
		if strings.HasPrefix(pgErr.Code, "42") {
			message = pgErr.Message // SQL identifiers and syntax, no bound values.
		}
		return &pgconn.PgError{Code: pgErr.Code, Message: message, ConstraintName: pgErr.ConstraintName}
	}
	return errors.New("PostgreSQL operation failed")
}

// IsUniqueViolation handles an expected uniqueness race on either engine.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	var sqliteErr sqlite3.Error
	return errors.As(err, &pgErr) && pgErr.Code == "23505" ||
		errors.As(err, &sqliteErr) && (sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique || sqliteErr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey)
}

func TableExists(ctx context.Context, handle *sql.DB, name string) (bool, error) {
	query := "SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)"
	if IsPostgres(handle) {
		query = "SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_tables WHERE schemaname = 'public' AND tablename = ?)"
	}
	var present bool
	err := handle.QueryRowContext(ctx, query, name).Scan(&present)
	return present, err
}

// Ordinal names the stable insertion order used to break ties for rows whose
// public key is not the insertion order.
func Ordinal(handle *sql.DB) string {
	if IsPostgres(handle) {
		return "vidora_ordinal"
	}
	return "rowid"
}

// postgresBinds rewrites Vidora's shared positional markers and leaves SQL
// literals, quoted identifiers, comments, and PostgreSQL function bodies intact.
func postgresBinds(query string) string {
	if !strings.Contains(query, "?") {
		return query
	}
	var out strings.Builder
	out.Grow(len(query))
	position := 0
	for i := 0; i < len(query); {
		start := i
		i++
		switch {
		case query[start] == '?':
			position++
			out.WriteByte('$')
			out.WriteString(strconv.Itoa(position))
			continue
		case query[start] == '\'' || query[start] == '"':
			i = endQuoted(query, start)
		case strings.HasPrefix(query[start:], "--"):
			i = endDelimited(query, start+2, "\n")
		case strings.HasPrefix(query[start:], "/*"):
			i = endDelimited(query, start+2, "*/")
		case query[start] == '$':
			for i < len(query) && (query[i] == '_' || query[i] >= 'a' && query[i] <= 'z' || query[i] >= 'A' && query[i] <= 'Z') {
				i++
			}
			if i < len(query) && query[i] == '$' {
				i = endDelimited(query, i+1, query[start:i+1])
			}
		}
		out.WriteString(query[start:i])
	}
	return out.String()
}

func endQuoted(query string, start int) int {
	quote := query[start]
	for i := start + 1; i < len(query); i++ {
		if query[i] == quote {
			if i+1 == len(query) || query[i+1] != quote {
				return i + 1
			}
			i++
		}
	}
	return len(query)
}

func endDelimited(query string, start int, delimiter string) int {
	if end := strings.Index(query[start:], delimiter); end >= 0 {
		return start + end + len(delimiter)
	}
	return len(query)
}
