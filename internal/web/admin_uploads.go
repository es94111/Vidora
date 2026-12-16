package web

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/ai"
)

const (
	defaultMaxUploadBytes int64 = 2 * 1024 * 1024 * 1024
	uploadChunkBytes      int64 = 256 * 1024
)

// maxUploadBytes reads VIDORA_MAX_UPLOAD_BYTES like the Python loader: an
// unset or blank value keeps the 2 GiB default and underscores are ignored.
func maxUploadBytes() (int64, error) {
	raw := strings.TrimSpace(os.Getenv("VIDORA_MAX_UPLOAD_BYTES"))
	if raw == "" {
		return defaultMaxUploadBytes, nil
	}
	value, err := strconv.ParseInt(strings.ReplaceAll(raw, "_", ""), 10, 64)
	if err != nil {
		return 0, admin.New(http.StatusInternalServerError, "VIDORA_MAX_UPLOAD_BYTES 設定無效，必須是整數字元數。")
	}
	if value <= 0 {
		return 0, admin.New(http.StatusInternalServerError, "VIDORA_MAX_UPLOAD_BYTES 設定無效，必須大於 0。")
	}
	return value, nil
}

func sizeLabel(size int64) string {
	const (
		kib = int64(1024)
		mib = 1024 * kib
		gib = 1024 * mib
	)
	for _, unit := range []struct {
		size  int64
		label string
	}{{gib, "GiB"}, {mib, "MiB"}, {kib, "KiB"}} {
		if size >= unit.size {
			amount := float64(size) / float64(unit.size)
			if amount == float64(int64(amount)) {
				return fmt.Sprintf("%.0f %s", amount, unit.label)
			}
			return fmt.Sprintf("%.1f %s", amount, unit.label)
		}
	}
	return fmt.Sprintf("%d bytes", size)
}

func (s *Server) adminTestTranscription(r *http.Request, actor, serviceID string) (int, any, error) {
	if s.admin == nil || s.dataDir == "" {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	extension := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Audio-Extension")))
	if _, ok := ai.GeminiAudioTypes[extension]; !ok {
		return 0, nil, admin.New(http.StatusUnsupportedMediaType,
			"不支援此音訊格式；請選擇 WAV、MP3、AIFF、AAC、OGG、FLAC、M4A、OPUS 或 WEBM。")
	}
	length := r.ContentLength
	if length < 0 {
		length = 0
	}
	if length <= 0 {
		return 0, nil, admin.New(http.StatusBadRequest, "音訊樣本不可為空。")
	}
	limit, err := maxUploadBytes()
	if err != nil {
		return 0, nil, err
	}
	if length > limit {
		return 0, nil, admin.New(http.StatusRequestEntityTooLarge,
			fmt.Sprintf("音訊樣本超過上傳上限（%s）。", sizeLabel(limit)))
	}
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return 0, nil, err
	}
	sample, err := os.CreateTemp(s.dataDir, "*"+extension)
	if err != nil {
		return 0, nil, err
	}
	path := sample.Name()
	defer os.Remove(path)
	if err := copyExact(sample, r.Body, length); err != nil {
		sample.Close()
		return 0, nil, err
	}
	if err := sample.Close(); err != nil {
		return 0, nil, err
	}
	result, err := s.admin.TestTranscription(r.Context(), actor, serviceID, path)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, result, nil
}

// copyExact streams exactly length bytes, reporting a body that ends early as
// the incomplete-upload refusal instead of a generic I/O error.
func copyExact(destination *os.File, source io.Reader, length int64) error {
	buffer := make([]byte, uploadChunkBytes)
	remaining := length
	for remaining > 0 {
		chunk := int64(len(buffer))
		if remaining < chunk {
			chunk = remaining
		}
		read, err := io.ReadFull(source, buffer[:chunk])
		if read > 0 {
			if _, writeErr := destination.Write(buffer[:read]); writeErr != nil {
				return writeErr
			}
			remaining -= int64(read)
		}
		if err != nil {
			return admin.New(http.StatusBadRequest, "音訊上傳資料不完整。")
		}
	}
	return nil
}
