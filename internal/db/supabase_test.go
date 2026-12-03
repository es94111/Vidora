package db

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The DSNs below use fake credentials. postgresConfig only parses the URL;
// no connection is made.

func TestPostgresConfigSupabaseSessionPooler(t *testing.T) {
	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@aws-0-ap-northeast-1.pooler.supabase.com:5432/postgres")
	if err != nil {
		t.Fatal(err)
	}
	if conf.TLSConfig == nil {
		t.Fatal("Supabase session pooler without sslmode must get an explicit TLS config")
	}
	if conf.TLSConfig.ServerName != conf.Host || conf.TLSConfig.InsecureSkipVerify {
		t.Errorf("TLS config must verify the pooler host: %+v", conf.TLSConfig)
	}
	if conf.TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Errorf("TLS min version = %x, want TLS 1.2", conf.TLSConfig.MinVersion)
	}
	if len(conf.Fallbacks) != 0 {
		t.Errorf("plaintext fallback from pgx prefer mode must be dropped, got %d fallbacks", len(conf.Fallbacks))
	}
	if conf.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol {
		t.Error("session pooler must keep the pgx default exec mode, not the simple protocol")
	}
	if conf.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement {
		t.Errorf("exec mode = %v, want pgx default (cache statement)", conf.DefaultQueryExecMode)
	}
}

func TestPostgresConfigSupabaseTransactionPooler(t *testing.T) {
	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@aws-0-ap-northeast-1.pooler.supabase.com:6543/postgres")
	if err != nil {
		t.Fatal(err)
	}
	if conf.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
		t.Errorf("exec mode = %v, want simple protocol for the transaction pooler", conf.DefaultQueryExecMode)
	}
	if conf.TLSConfig == nil || conf.TLSConfig.InsecureSkipVerify {
		t.Errorf("transaction pooler must also get verified TLS: %+v", conf.TLSConfig)
	}
}

func TestPostgresConfigSupabaseTrailingDotHost(t *testing.T) {
	// The absolute-FQDN form (terminal root dot) is the same Supabase
	// endpoint: it must still get verified TLS and the transaction-pooler
	// exec mode, not silently fall back to pgx's unverified prefer mode.
	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@aws-0-ap-northeast-1.pooler.supabase.com.:6543/postgres")
	if err != nil {
		t.Fatalf("postgresConfig: %v", err)
	}
	if conf.TLSConfig == nil || conf.TLSConfig.InsecureSkipVerify {
		t.Errorf("trailing-dot pooler host must get verified TLS: %+v", conf.TLSConfig)
	}
	if conf.TLSConfig != nil && conf.TLSConfig.ServerName != "aws-0-ap-northeast-1.pooler.supabase.com" {
		t.Errorf("ServerName = %q, want the dot-stripped pooler host", conf.TLSConfig.ServerName)
	}
	if len(conf.Fallbacks) != 0 {
		t.Errorf("plaintext fallback must be dropped, got %d fallbacks", len(conf.Fallbacks))
	}
	if conf.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
		t.Errorf("trailing-dot transaction pooler must use simple protocol, got %v", conf.DefaultQueryExecMode)
	}
}

func TestPostgresConfigSupabaseTransactionPoolerExplicitExecMode(t *testing.T) {
	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@aws-0-ap-northeast-1.pooler.supabase.com:6543/postgres?default_query_exec_mode=exec")
	if err != nil {
		t.Fatal(err)
	}
	if conf.DefaultQueryExecMode != pgx.QueryExecModeExec {
		t.Errorf("exec mode = %v, want the explicitly configured exec mode", conf.DefaultQueryExecMode)
	}
}

// Regression test: a DSN that points sslrootcert at a project CA bundle
// (without setting sslmode) must keep the RootCAs pgx loaded from that
// file while still gaining verified TLS. Replacing the whole TLS config
// would silently drop the CA and break such deployments.
func TestPostgresConfigSupabaseSSLRootCertPreserved(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "vidora-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}

	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@aws-0-ap-northeast-1.pooler.supabase.com:5432/postgres?sslrootcert=" + caPath)
	if err != nil {
		t.Fatal(err)
	}
	if conf.TLSConfig == nil {
		t.Fatal("TLS config must not be nil")
	}
	if conf.TLSConfig.RootCAs == nil {
		t.Error("RootCAs loaded by pgx from sslrootcert must be preserved")
	}
	if conf.TLSConfig.InsecureSkipVerify {
		t.Error("certificate verification must be enabled")
	}
	if conf.TLSConfig.ServerName != conf.Host {
		t.Errorf("ServerName = %q, want the pooler host %q", conf.TLSConfig.ServerName, conf.Host)
	}
	if conf.TLSConfig.MinVersion < tls.VersionTLS12 {
		t.Errorf("MinVersion = %x, want at least TLS 1.2", conf.TLSConfig.MinVersion)
	}
	if len(conf.Fallbacks) != 0 {
		t.Errorf("plaintext fallback must be dropped, got %d fallbacks", len(conf.Fallbacks))
	}
}

func TestPostgresConfigSupabaseExplicitSSLModeDisable(t *testing.T) {
	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@db.abc123.supabase.co:5432/postgres?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if conf.TLSConfig != nil {
		t.Errorf("explicit sslmode=disable must be respected, got TLS config %+v", conf.TLSConfig)
	}
}

func TestPostgresConfigNonSupabaseUnchanged(t *testing.T) {
	conf, err := postgresConfig("postgres://vidora:fake-password@postgres.example.com:5432/vidora")
	if err != nil {
		t.Fatal(err)
	}
	// pgx defaults to sslmode=prefer (unverified TLS with a plaintext
	// fallback). The Supabase defaults must not leak into other hosts:
	// self-hosted deployments keep exactly the pgx behaviour they had.
	if conf.TLSConfig == nil || !conf.TLSConfig.InsecureSkipVerify || conf.TLSConfig.MinVersion != 0 {
		t.Errorf("non-Supabase TLS config must stay at the pgx prefer default: %+v", conf.TLSConfig)
	}
	if conf.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement {
		t.Errorf("exec mode = %v, want pgx default (cache statement)", conf.DefaultQueryExecMode)
	}
}

func TestIsSupabaseHost(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"db.abc123.supabase.co", true},
		{"aws-0-ap-northeast-1.pooler.supabase.com", true},
		{"supabase.co", true},
		{"pooler.supabase.com", true},
		{"db.abc123.supabase.co.", true},
		{"aws-0-ap-northeast-1.pooler.supabase.com.", true},
		{"supabase.co.", true},
		{"DB.ABC123.SUPABASE.CO.", true},
		{"supabase.co..", false},
		{"notsupabase.co", false},
		{"evilsupabase.co", false},
		{"supabase.co.evil.com", false},
		{"pooler.supabase.com.evil.com", false},
		{"localhost", false},
		{"postgres.example.com", false},
	} {
		if got := isSupabaseHost(tc.host); got != tc.want {
			t.Errorf("isSupabaseHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
