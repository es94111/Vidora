package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
)

// S3ObjectInfo describes the exact bytes stored under an object key.
type S3ObjectInfo struct {
	Size        int64
	ETag        string
	ContentType string
}

func (s *S3Storage) StatObject(ctx context.Context, key string) (S3ObjectInfo, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, s.objectURL(key), nil)
	if err != nil {
		return S3ObjectInfo{}, err
	}
	response, err := s.do(request)
	var missing s3NotFound
	if errors.As(err, &missing) {
		return S3ObjectInfo{}, fmt.Errorf("%w: %s", fs.ErrNotExist, missing)
	}
	if err != nil {
		return S3ObjectInfo{}, err
	}
	defer response.Body.Close()
	info := S3ObjectInfo{
		Size: response.ContentLength, ETag: response.Header.Get("ETag"),
		ContentType: response.Header.Get("Content-Type"),
	}
	if info.Size < 0 || info.ETag == "" {
		return S3ObjectInfo{}, errors.New("S3 物件缺少長度或 ETag")
	}
	return info, nil
}

// OpenObject reads the entire object only if the version seen by StatObject
// is still available. The caller owns the response body.
func (s *S3Storage) OpenObject(ctx context.Context, key string, info S3ObjectInfo) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("If-Match", info.ETag)
	request.Header.Set("Accept-Encoding", "identity")
	response, err := s.do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("ETag") != info.ETag || response.ContentLength != info.Size {
		response.Body.Close()
		return nil, errors.New("S3 物件在備份讀取期間發生變更")
	}
	return response.Body, nil
}
