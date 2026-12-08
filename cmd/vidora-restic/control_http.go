package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/resticcontrol"
)

const controlPort = "8080"

func serveControl(ctx context.Context, settings config) error {
	token := os.Getenv(resticcontrol.TokenEnv)
	if !resticcontrol.ValidToken(token) {
		return errors.New("請設定有效的 VIDORA_RESTIC_CONTROL_TOKEN")
	}
	control, err := openController(settings, os.Getenv("VIDORA_BACKUP_AT"))
	if err != nil {
		return err
	}
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()

	server := &http.Server{
		Handler: control.handler(lifetime, token), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 6 * time.Second, WriteTimeout: 6 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 8 << 10,
	}
	listener, err := net.Listen("tcp", ":"+controlPort)
	if err != nil {
		return err
	}
	var loops sync.WaitGroup
	loops.Go(func() { control.schedule(lifetime) })
	loops.Go(func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for lifetime.Err() == nil {
			control.refreshSnapshots(lifetime)
			select {
			case <-ticker.C:
			case <-lifetime.Done():
			}
		}
	})
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	select {
	case <-ctx.Done():
	case err = <-result:
	}
	cancel()
	drain, stop := context.WithTimeout(context.Background(), 6*time.Second)
	defer stop()
	shutdownErr := server.Shutdown(drain)
	loops.Wait()
	control.runs.Wait()
	control.mu.Lock()
	control.flushLocked()
	control.mu.Unlock()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, shutdownErr)
}

func (c *controller) handler(lifetime context.Context, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		controlJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET "+resticcontrol.StatusPath, func(w http.ResponseWriter, _ *http.Request) {
		controlJSON(w, http.StatusOK, c.status())
	})
	mux.HandleFunc("PUT "+resticcontrol.SchedulePath, func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		schedule, err := resticcontrol.ReadSchedule(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			controlError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := c.saveSchedule(schedule, time.Now()); err != nil {
			controlError(w, http.StatusServiceUnavailable, "無法保存 Restic 備份排程")
			return
		}
		controlJSON(w, http.StatusOK, c.status())
	})
	mux.HandleFunc("POST "+resticcontrol.RunPath, func(w http.ResponseWriter, _ *http.Request) {
		run, err := c.start(lifetime, "manual")
		switch {
		case errors.Is(err, errWorkDirBusy):
			controlError(w, http.StatusConflict, resticcontrol.ErrBusy.Error())
		case err != nil:
			controlError(w, http.StatusServiceUnavailable, resticcontrol.ErrUnavailable.Error())
		default:
			controlJSON(w, http.StatusAccepted, run)
		}
	})
	bearer := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/healthz" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), bearer) != 1 {
			controlError(w, http.StatusUnauthorized, "需要 Restic 服務憑證")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func controlJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func controlError(w http.ResponseWriter, code int, message string) {
	controlJSON(w, code, map[string]string{"error": message})
}

func checkControlHealth(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+controlPort+"/healthz", nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("Restic 控制服務尚未就緒")
	}
	return nil
}
