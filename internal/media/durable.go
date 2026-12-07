package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// OpenObject opens an entire private object under the caller's I/O deadline.
func OpenObject(ctx context.Context, storage Storage, key string) (io.ReadCloser, error) {
	if bucket, ok := storage.(*S3Storage); ok {
		return bucket.openObject(ctx, key)
	}
	body, _, err := storage.OpenRange(key, 0, -1)
	return body, err
}

func (s *S3Storage) openObject(ctx context.Context, key string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return nil, err
	}
	s.sign(request, "UNSIGNED-PAYLOAD")
	response, err := s.client().Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusOK {
		return response.Body, nil
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode == http.StatusNotFound && !bytes.Contains(data, []byte("<Code>NoSuchBucket</Code>")) {
		return nil, os.ErrNotExist
	}
	return nil, s3StatusError(request.Method, response.StatusCode, data)
}

// SaveDurableObject makes a bounded object recoverable after a worker exits.
// Local storage uses the destination volume for atomic rename and syncs the
// resulting directory entry. A cloud backend acknowledges the complete PUT.
func SaveDurableObject(ctx context.Context, storage Storage, tempDir, key, contentType string, data []byte) error {
	if upload, ok := storage.(Uploader); ok {
		return upload.Upload(ctx, key, bytes.NewReader(data), int64(len(data)), contentType)
	}
	var targetDir string
	if local, ok := storage.(*LocalStorage); ok {
		path, err := local.resolve(key)
		if err != nil {
			return err
		}
		targetDir = filepath.Dir(path)
		if err := os.MkdirAll(targetDir, 0o700); err != nil {
			return err
		}
		tempDir = targetDir
	}
	var file *os.File
	var err error
	if targetDir != "" {
		file, err = os.OpenFile(filepath.Join(targetDir, filepath.Base(key)+".upload"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	} else {
		file, err = os.CreateTemp(tempDir, ".vidora-private-object-")
	}
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	if _, err := storage.Save(key, file.Name(), contentType); err != nil {
		return err
	}
	if targetDir == "" {
		return nil
	}
	// Directory entries may be new for this version, part, and namespace.
	// Sync their parents up to the volume's root before acknowledging the PUT.
	local := storage.(*LocalStorage)
	for dir := targetDir; ; dir = filepath.Dir(dir) {
		entry, err := os.Open(dir)
		if err != nil {
			return err
		}
		if err := errors.Join(entry.Sync(), entry.Close()); err != nil {
			return err
		}
		if dir == local.Root || dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// DeleteDurableObject also removes an incomplete local write left by a worker.
func DeleteDurableObject(parent context.Context, storage Storage, key string) error {
	if bucket, ok := storage.(*S3Storage); ok {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, http.MethodDelete, bucket.objectURL(key), nil)
		if err != nil {
			return err
		}
		response, err := bucket.do(request)
		if err != nil {
			return err
		}
		return response.Body.Close()
	}
	err := storage.Delete(key)
	if local, ok := storage.(*LocalStorage); ok {
		err = errors.Join(err, local.Delete(key+".upload"))
	}
	return err
}
