package main

import (
	"context"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestClusterWorkerPrivatePeers(t *testing.T) {
	f := &fakeVideo{}
	h := clusterHandler(f, func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host != "vidora-youtube-clients" {
			t.Fatalf("unexpected client service %s", host)
		}
		return []netip.Addr{netip.MustParseAddr("10.42.0.10")}, nil
	})
	const host = "vidora-youtube:17644"
	const peer = "10.42.0.10:1234"
	const input = `{"url":"https://youtu.be/DTi8wZ1a1TA","edge":720}`
	for _, tc := range []struct {
		host, peer, origin, data string
		want                     int
	}{
		{host, "10.42.0.11:1234", "", input, 403},
		{host, "127.0.0.1:1234", "", input, 403},
		{"untrusted.test", peer, "", input, 403},
		{host, peer, "https://web.example", input, 403},
		{host, peer, "", `{"url":"http://internal.invalid"}`, 400},
		{host, peer, "", `{"url":"https://youtu.be/DTi8wZ1a1TA","edge":720,"resolution":"highest"}`, 400},
		{host, peer, "", input, 200},
	} {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/v1/download", strings.NewReader(tc.data))
		r.RemoteAddr = tc.peer
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Forwarded-For", "10.42.0.10")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("unexpected response: %d, want %d", w.Code, tc.want)
		}
	}
	if f.calls != 1 || f.edge != 720 {
		t.Fatal("unexpected downloads")
	}
}
