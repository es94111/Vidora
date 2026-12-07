//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func lockWorkDir(workDir string) (func(), error) {
	lock, err := os.OpenFile(filepath.Join(workDir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("無法取得備份工作鎖：%w", err)
	}
	return func() { lock.Close() }, nil
}
