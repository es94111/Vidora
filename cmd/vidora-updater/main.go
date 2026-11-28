// Command vidora-updater runs the private Docker Compose updater beside the
// application. Only this container mounts the Docker socket.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/es94111/vidora/internal/updater"
)

func main() {
	probe := flag.Bool("healthcheck", false, "probe the local status endpoint and exit")
	flag.Parse()
	if *probe {
		if err := healthcheck(); err != nil {
			fmt.Fprintln(os.Stderr, "更新服務健康檢查失敗。")
			os.Exit(1)
		}
		return
	}
	settings, err := updater.PrepareFromEnvironment()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Docker 更新服務無法啟動；請檢查權杖、設定與狀態儲存空間。")
		os.Exit(1)
	}
	instance, err := updater.NewUpdater(settings, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Docker 更新服務無法啟動；請檢查權杖、設定與狀態儲存空間。")
		os.Exit(1)
	}
	server := &http.Server{
		Addr:              net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port)),
		Handler:           updater.NewHandler(instance),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "Docker 更新服務無法啟動；請檢查權杖、設定與狀態儲存空間。")
		os.Exit(1)
	}
}

// healthcheck lets the container probe its own /status endpoint through this
// binary: the image has no curl, and /status requires the bearer token.
func healthcheck() error {
	settings, err := updater.FromEnvironment()
	if err != nil {
		return err
	}
	host := settings.Host
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := "http://" + net.JoinHostPort(host, strconv.Itoa(settings.Port)) + "/status"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+settings.Token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status endpoint returned %d", response.StatusCode)
	}
	return nil
}
