package media

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ByteRange is a resolved request range. Partial reports whether the client
// asked for a range at all, which decides between 200 and 206.
type ByteRange struct {
	Start   int64
	End     int64
	Partial bool
}

// ParseRange resolves a Range header against a known object size. ok is false
// when the header is malformed or unsatisfiable, which the caller must answer
// with 416 and a "bytes */size" Content-Range.
//
// The rules match server.py's _stream_object exactly: a single "bytes=" range,
// an optional suffix form, and no support for multiple ranges.
func ParseRange(header string, size int64) (ByteRange, bool) {
	if header == "" {
		return ByteRange{Start: 0, End: size - 1, Partial: false}, true
	}
	spec, found := strings.CutPrefix(header, "bytes=")
	if !found {
		return ByteRange{}, false
	}
	first, last, found := strings.Cut(spec, "-")
	if !found {
		return ByteRange{}, false
	}
	if first == "" && last == "" {
		return ByteRange{}, false
	}
	if strings.ContainsAny(first+last, "-") {
		return ByteRange{}, false
	}
	var start, end int64
	if first == "" {
		suffix, err := strconv.ParseInt(last, 10, 64)
		if err != nil || suffix <= 0 || size <= 0 {
			return ByteRange{}, false
		}
		start = max(0, size-suffix)
		end = size - 1
	} else {
		parsed, err := strconv.ParseInt(first, 10, 64)
		if err != nil {
			return ByteRange{}, false
		}
		start = parsed
		if last == "" {
			end = size - 1
		} else {
			parsed, err := strconv.ParseInt(last, 10, 64)
			if err != nil {
				return ByteRange{}, false
			}
			end = parsed
		}
	}
	if size <= 0 || start >= size || end < start {
		return ByteRange{}, false
	}
	return ByteRange{Start: start, End: min(end, size-1), Partial: true}, true
}

// ServeOptions describes one private object stream.
type ServeOptions struct {
	Key          string
	MimeType     string
	Filename     string
	CacheControl string
	// Allowed is re-checked before the first byte and then periodically while
	// streaming, so a revoked share stops a download that is already running.
	Allowed func() bool
	// ErrorWriter renders the JSON error body. PR-11 passes the web package's
	// writer; the default keeps this package usable on its own.
	ErrorWriter func(w http.ResponseWriter, status int, message string)
	// RecheckInterval defaults to one second.
	RecheckInterval time.Duration
	// Now is injectable for tests.
	Now func() time.Time
}

func writeError(w http.ResponseWriter, opts *ServeOptions, status int, message string) {
	if opts.ErrorWriter != nil {
		opts.ErrorWriter(w, status, message)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": message})
}

func notSatisfiable(w http.ResponseWriter, size int64) {
	w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
}

// ServeObject streams one private object with range support.
func ServeObject(w http.ResponseWriter, r *http.Request, storage Storage, opts ServeOptions) {
	cacheControl := opts.CacheControl
	if cacheControl == "" {
		cacheControl = "private, max-age=0, must-revalidate"
	}
	size, err := storage.Size(opts.Key)
	if err != nil {
		writeError(w, &opts, http.StatusInternalServerError, "無法讀取影片檔案。")
		return
	}
	header := r.Header.Get("Range")
	resolved, ok := ParseRange(header, size)
	if !ok {
		notSatisfiable(w, size)
		return
	}
	stream, size, err := storage.OpenRange(opts.Key, resolved.Start, resolved.End)
	if err != nil {
		writeError(w, &opts, http.StatusInternalServerError, "無法讀取影片檔案。")
		return
	}
	defer stream.Close()
	if resolved.Start >= size {
		notSatisfiable(w, size)
		return
	}
	actualEnd := min(resolved.End, size-1)
	length := actualEnd - resolved.Start + 1
	if opts.Allowed != nil && !opts.Allowed() {
		writeError(w, &opts, http.StatusForbidden, "影片觀看授權已失效。")
		return
	}
	interval := opts.RecheckInterval
	if interval <= 0 {
		interval = time.Second
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	mimeType := opts.MimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	status := http.StatusOK
	if resolved.Partial {
		status = http.StatusPartialContent
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if opts.Filename != "" {
		w.Header().Set("Content-Disposition",
			"attachment; filename*=UTF-8''"+url.PathEscape(opts.Filename))
	}
	if resolved.Partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", resolved.Start, actualEnd, size))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}

	remaining := length
	lastCheck := now()
	for remaining > 0 {
		chunk := make([]byte, min(1<<20, remaining))
		read, err := stream.Read(chunk)
		if read > 0 {
			if opts.Allowed != nil && now().Sub(lastCheck) >= interval {
				if !opts.Allowed() {
					// The response already started; stop writing and let the
					// server close the connection short of Content-Length.
					return
				}
				lastCheck = now()
			}
			if _, err := w.Write(chunk[:read]); err != nil {
				return
			}
			remaining -= int64(read)
		}
		if err != nil {
			// Headers are already sent; a short body is the only honest signal
			// that the reader failed mid-stream.
			return
		}
	}
}
