package db

import (
	"crypto/tls"
	"testing"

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

func TestPostgresConfigSupabaseTransactionPoolerExplicitExecMode(t *testing.T) {
	conf, err := postgresConfig("postgres://postgres.abc123:fake-password@aws-0-ap-northeast-1.pooler.supabase.com:6543/postgres?default_query_exec_mode=exec")
	if err != nil {
		t.Fatal(err)
	}
	if conf.DefaultQueryExecMode != pgx.QueryExecModeExec {
		t.Errorf("exec mode = %v, want the explicitly configured exec mode", conf.DefaultQueryExecMode)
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
