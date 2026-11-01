// Command vidora-updater runs the private Docker Compose updater beside the
// application. Only this container mounts the Docker socket.
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/es94111/vidora/internal/updater"
)

func main() {
	settings, err := updater.FromEnvironment()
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
