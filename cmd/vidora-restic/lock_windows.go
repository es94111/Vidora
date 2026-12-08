package main

import "errors"

func lockFile(string) (func(), error) {
	return nil, errors.New("Windows 請透過 Docker Linux 容器執行 Vidora 備份")
}
