package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"time"
)

// The ClusterIP and headless client Service must remain private. Match the
// actual TCP peer against the app pods, never a forwarded request header.
func clusterHandler(f extractor, lookup func(context.Context, string, string) ([]netip.Addr, error)) http.Handler {
	handle := videoHandler(f, 2)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().IsPrivate() || r.Host != "vidora-youtube:17644" || r.Method != "POST" || r.Header.Get("Origin") != "" {
			http.Error(w, "forbidden", 403)
			return
		}
		dns, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		peers, err := lookup(dns, "ip", "vidora-youtube-clients")
		cancel()
		if err != nil || !slices.Contains(peers, peer.Addr().Unmap()) {
			http.Error(w, "forbidden", 403)
			return
		}
		ctx, stop := context.WithTimeout(r.Context(), 45*time.Minute)
		defer stop()
		w.Header().Set("Cache-Control", "no-store")
		handle.ServeHTTP(w, r.WithContext(ctx))
	})
}

func serveWorker(ctx context.Context, f extractor) error {
	srv := &http.Server{Addr: ":17644", Handler: clusterHandler(f, net.DefaultResolver.LookupNetIP),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 46 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
