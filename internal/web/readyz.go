package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// readyz verifies the database, expected schema, data mount and build identity
// with a bounded timeout. Details go to the log only; the response body carries
// no schema or version data.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.checkReady(ctx); err != nil {
		s.logger.Warn("readiness 檢查未通過", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) checkReady(ctx context.Context) error {
	if s.build.Revision == "" {
		return errors.New("client build 尚未初始化")
	}
	if s.db == nil {
		return nil // skeleton mode: no database to verify
	}
	var probe int
	if err := s.db.QueryRowContext(ctx, "SELECT 1").Scan(&probe); err != nil {
		return fmt.Errorf("資料庫不可用：%w", err)
	}
	current, err := store.CurrentVersion(ctx, s.db)
	if err != nil {
		return fmt.Errorf("無法讀取資料庫版本：%w", err)
	}
	if latest := store.LatestVersion(); current != latest {
		return fmt.Errorf("資料庫版本 v%d 與程式期望的 v%d 不符", current, latest)
	}
	if s.dataDir != "" {
		info, err := os.Stat(s.dataDir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("資料目錄不可用：%v", err)
		}
	}
	return nil
}
