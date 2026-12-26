package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/downloader"
)

const (
	address  = "127.0.0.1:17643"
	maxBytes = 2 << 30
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	raw := flag.String("url", "", "單支公開 YouTube 影片網址")
	dir := flag.String("dir", "", "儲存資料夾，預設為 Downloads")
	edge := flag.Int("edge", 0, "短邊解析度，0 為最高畫質")
	origin := flag.String("origin", "", "只開放指定的 Vidora HTTPS 網站使用本機下載")
	worker := flag.Bool("cluster-worker", false, "僅供 Vidora 叢集內部使用的單片下載服務")
	flag.Parse()
	if runtime.GOOS == "darwin" {
		// Finder opens command-line programs without the user's shell profile.
		if err := os.Setenv("PATH", os.Getenv("PATH")+":/opt/homebrew/bin:/usr/local/bin"); err != nil {
			return err
		}
	}
	for _, tool := range []string{"yt-dlp", "ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("需要先安裝 %s", tool)
		}
	}
	f := &downloader.Fetcher{}
	if *worker {
		if *origin != "" || *raw != "" || *dir != "" || *edge != 0 {
			return errors.New("叢集模式不可同時指定桌面參數")
		}
		return serveWorker(ctx, f)
	}
	if *origin != "" {
		if *raw != "" || *dir != "" || *edge != 0 || !validOrigin(*origin) {
			return errors.New("連線模式只接受 -origin https://你的網站，不含路徑。")
		}
		server := &http.Server{
			Addr: address, Handler: newBridge(*origin, f),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			IdleTimeout:       30 * time.Second,
			MaxHeaderBytes:    8 << 10,
			BaseContext:       func(net.Listener) context.Context { return ctx },
		}
		go func() { <-ctx.Done(); _ = server.Close() }()
		fmt.Printf("Vidora 本機下載只接受 %s。請保持視窗開啟，按 Control+C 停止。\n", *origin)
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
	if *raw == "" {
		fmt.Print("貼上有權下載的 YouTube 影片網址，再按 Enter：")
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			return errors.New("未輸入網址。")
		}
		*raw = scanner.Text()
	}
	target := videoURL(*raw)
	if target == "" || *edge < 0 || *edge > 16384 {
		return errors.New("請提供單部 YouTube 影片網址及有效的解析度。")
	}
	if *dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*dir = filepath.Join(home, "Downloads")
	}
	if err := os.MkdirAll(*dir, 0700); err != nil {
		return err
	}
	// Never reuse a directory containing another download, even on a retry.
	out, err := os.MkdirTemp(*dir, "Vidora-"+strings.TrimPrefix(target, "https://www.youtube.com/watch?v=")+"-")
	if err != nil {
		return err
	}
	fmt.Println("正在下載，請保持視窗開啟…")
	result, err := download(ctx, f, target, out, *edge, maxBytes)
	if err != nil {
		return err
	}
	fmt.Println("影片已儲存", result.Path)
	return nil
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && origin == "https://"+u.Host
}
