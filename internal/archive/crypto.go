// Package archive ports vidora/backups.py, vidora/archive_crypto.py and
// vidora/restore.py: authenticated database/media archives and the swap that
// installs one.
//
// Both formats stay readable in both directions: an archive written by the
// Python service must restore under Go and vice versa.
package archive

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// Archive framing constants, byte-for-byte identical to archive_crypto.py.
const (
	magic       = "VIDORA\x00\x03"
	legacyMagic = "VIDORA\x00\x02"

	magicLen    = 8
	saltLen     = 16
	nonceLen    = 12
	headerLen   = magicLen + saltLen + nonceLen
	saltOffset  = magicLen
	nonceOffset = magicLen + saltLen
	tagLen      = 16

	// Chunk is the largest plaintext frame (1 MiB) the format allows.
	Chunk = 1024 * 1024

	legacyInfo = "Vidora database backup archive v2"
	frameInfo  = "Vidora database backup archive v3"
)

// Format errors. Messages match archive_crypto.py because operators and tests
// match on them.
var (
	ErrTruncated = errors.New("Truncated encrypted archive")
	ErrFrameSize = errors.New("Invalid encrypted frame size")
	ErrTrailing  = errors.New("Trailing encrypted archive content")
	ErrLegacy    = errors.New("Legacy/plaintext or unsupported backup refused; explicitly convert it offline first.")
	ErrTooLarge  = errors.New("Encrypted archive exceeds size limit")
	ErrAuth      = errors.New("Encrypted archive authentication failed: wrong key or damaged archive.")
)

// derive expands key into a 32-byte AES key. HKDF-SHA256 with the same salt and
// info string as Python's cryptography.HKDF.
func derive(key, salt []byte, info string) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("archive key must be exactly 32 bytes")
	}
	return hkdf.Key(sha256.New, key, salt, info, 32)
}

func newAEAD(key, salt []byte, info string) (cipher.AEAD, error) {
	expanded, err := derive(key, salt, info)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(expanded)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func headerFor(salt, nonce []byte) []byte {
	header := make([]byte, 0, headerLen)
	header = append(header, magic...)
	header = append(header, salt...)
	return append(header, nonce...)
}

// frameNonce reuses the header's nonce prefix (8 bytes) and replaces its last
// 4 bytes with the frame sequence, so every frame gets a distinct nonce.
func frameNonce(header []byte, sequence uint32) []byte {
	nonce := make([]byte, 0, nonceLen)
	nonce = append(nonce, header[nonceOffset:headerLen-4]...)
	return binary.BigEndian.AppendUint32(nonce, sequence)
}

func frameAdditional(header, length []byte, sequence uint32) []byte {
	additional := make([]byte, 0, headerLen+8)
	additional = append(additional, header...)
	additional = binary.BigEndian.AppendUint32(additional, sequence)
	return append(additional, length...)
}

// Writer encrypts a v3 stream of independent 1 MiB frames followed by an
// authenticated empty terminator. Memory stays bounded at one frame.
type Writer struct {
	stream io.Writer
	header []byte
	aead   cipher.AEAD
	index  uint32
	buffer []byte
	closed bool
}

// NewWriter starts a v3 archive. An explicit salt and nonce make the ciphertext
// reproducible, which is how the cross-language test pins the format.
func NewWriter(stream io.Writer, key, salt, nonce []byte) (*Writer, error) {
	if len(salt) != saltLen || len(nonce) != nonceLen {
		return nil, errors.New("archive salt and nonce must be 16 and 12 bytes")
	}
	header := headerFor(salt, nonce)
	aead, err := newAEAD(key, header[saltOffset:nonceOffset], frameInfo)
	if err != nil {
		return nil, err
	}
	writer := &Writer{stream: stream, header: header, aead: aead, buffer: make([]byte, 0, Chunk)}
	if stream == nil {
		return writer, nil
	}
	if _, err := stream.Write(header); err != nil {
		return nil, err
	}
	return writer, nil
}

func (w *Writer) writeFrame(data []byte) error {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(data)))
	sealed := w.aead.Seal(nil, frameNonce(w.header, w.index), data, frameAdditional(w.header, length[:], w.index))
	if _, err := w.stream.Write(length[:]); err != nil {
		return err
	}
	if _, err := w.stream.Write(sealed); err != nil {
		return err
	}
	w.index++
	return nil
}

// Write buffers plaintext and emits a frame whenever 1 MiB is reached.
func (w *Writer) Write(p []byte) (int, error) {
	if w.closed {
		return 0, errors.New("encrypted archive writer is closed")
	}
	total := len(p)
	for len(p) > 0 {
		room := Chunk - len(w.buffer)
		if room > len(p) {
			room = len(p)
		}
		w.buffer = append(w.buffer, p[:room]...)
		p = p[room:]
		if len(w.buffer) == Chunk {
			if err := w.writeFrame(w.buffer); err != nil {
				return 0, err
			}
			w.buffer = w.buffer[:0]
		}
	}
	return total, nil
}

// Finish writes any partial frame and the empty terminator frame.
func (w *Writer) Finish() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if len(w.buffer) > 0 {
		if err := w.writeFrame(w.buffer); err != nil {
			return err
		}
		w.buffer = w.buffer[:0]
	}
	return w.writeFrame(nil)
}

// FileWriter is a Writer bound to a fresh file: the header is written at
// creation and Abort removes the file, so a failed backup leaves no partial
// archive behind (encrypted_writer's behaviour).
type FileWriter struct {
	*Writer
	file   *os.File
	path   string
	closed bool
}

// CreateFile creates path exclusively with mode 0600 and starts a v3 archive.
func CreateFile(path string, key []byte) (*FileWriter, error) {
	salt := make([]byte, saltLen)
	nonce := make([]byte, nonceLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return CreateFileWith(path, key, salt, nonce)
}

// CreateFileWith is CreateFile with a caller-supplied salt and nonce.
func CreateFileWith(path string, key, salt, nonce []byte) (*FileWriter, error) {
	writer, err := NewWriter(nil, key, salt, nonce)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		os.Remove(path)
		return nil, err
	}
	if _, err := file.Write(writer.header); err != nil {
		file.Close()
		os.Remove(path)
		return nil, err
	}
	writer.stream = file
	return &FileWriter{Writer: writer, file: file, path: path}, nil
}

// Commit finishes the stream, flushes it to disk and closes the file.
func (w *FileWriter) Commit() error {
	if w.closed {
		return nil
	}
	if err := w.Finish(); err != nil {
		w.Abort()
		return err
	}
	w.closed = true
	if err := w.file.Sync(); err != nil {
		w.file.Close()
		os.Remove(w.path)
		return err
	}
	if err := w.file.Close(); err != nil {
		os.Remove(w.path)
		return err
	}
	return nil
}

// Abort discards the archive. It is safe to call after Commit.
func (w *FileWriter) Abort() {
	w.closed = true
	if w.file != nil {
		w.file.Close()
	}
	os.Remove(w.path)
}

// frameReader decrypts frames on demand. It reports io.EOF at the authenticated
// terminator and fails closed on a damaged, truncated or extended stream.
type frameReader struct {
	stream io.Reader
	header []byte
	aead   cipher.AEAD
	index  uint32
	buffer []byte
	done   bool
}

func newFrameReader(stream io.Reader, header, key []byte) (*frameReader, error) {
	aead, err := newAEAD(key, header[saltOffset:nonceOffset], frameInfo)
	if err != nil {
		return nil, err
	}
	return &frameReader{stream: stream, header: header, aead: aead}, nil
}

func (r *frameReader) next() ([]byte, error) {
	if r.done {
		return nil, io.EOF
	}
	var length [4]byte
	if _, err := io.ReadFull(r.stream, length[:]); err != nil {
		return nil, ErrTruncated
	}
	size := binary.BigEndian.Uint32(length[:])
	if size > Chunk {
		return nil, ErrFrameSize
	}
	body := make([]byte, int(size)+tagLen)
	if _, err := io.ReadFull(r.stream, body); err != nil {
		return nil, ErrTruncated
	}
	plain, err := r.aead.Open(nil, frameNonce(r.header, r.index), body, frameAdditional(r.header, length[:], r.index))
	if err != nil {
		return nil, ErrAuth
	}
	if size == 0 {
		var trailing [1]byte
		if count, _ := io.ReadFull(r.stream, trailing[:]); count != 0 {
			return nil, ErrTrailing
		}
		r.done = true
		return nil, io.EOF
	}
	r.index++
	return plain, nil
}

// Read satisfies io.Reader.
func (r *frameReader) Read(p []byte) (int, error) {
	for len(r.buffer) == 0 {
		frame, err := r.next()
		if err != nil {
			return 0, err
		}
		r.buffer = frame
	}
	count := copy(p, r.buffer)
	r.buffer = r.buffer[count:]
	return count, nil
}

// authenticateFrames consumes every frame so nothing is extracted from a stream
// that is not fully authentic (decrypted_reader's first pass).
func authenticateFrames(stream io.Reader, header, key []byte) error {
	reader, err := newFrameReader(stream, header, key)
	if err != nil {
		return err
	}
	buffer := make([]byte, Chunk)
	for {
		_, err := reader.Read(buffer)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// authenticateLegacy verifies the original single-frame body and its tag.
func authenticateLegacy(file *os.File, size int64, header, key []byte) ([]byte, error) {
	if size < headerLen+tagLen {
		return nil, ErrTruncated
	}
	if _, err := file.Seek(headerLen, io.SeekStart); err != nil {
		return nil, err
	}
	sealed := make([]byte, size-headerLen)
	if _, err := io.ReadFull(file, sealed); err != nil {
		return nil, ErrTruncated
	}
	aead, err := newAEAD(key, header[saltOffset:nonceOffset], legacyInfo)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, header[nonceOffset:], sealed, header)
	if err != nil {
		return nil, ErrAuth
	}
	return plain, nil
}

// Reader is a fully authenticated plaintext view of an archive file. Creating it
// performs the same two passes as decrypted_reader: everything is authenticated
// before any byte reaches the extractor.
type Reader struct {
	file   *os.File
	stream io.Reader
	legacy []byte
	offset int64
	closed bool
}

// Open authenticates an archive and returns its plaintext bytes.
func Open(path string, key []byte, limit int64) (*Reader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	size := info.Size()
	if size > limit {
		file.Close()
		return nil, ErrTooLarge
	}
	header := make([]byte, headerLen)
	if _, err := io.ReadFull(file, header); err != nil {
		file.Close()
		return nil, ErrLegacy
	}
	switch string(header[:magicLen]) {
	case magic:
		if err := authenticateFrames(file, header, key); err != nil {
			file.Close()
			return nil, err
		}
		if _, err := file.Seek(headerLen, io.SeekStart); err != nil {
			file.Close()
			return nil, err
		}
		reader, err := newFrameReader(file, header, key)
		if err != nil {
			file.Close()
			return nil, err
		}
		return &Reader{file: file, stream: reader}, nil
	case legacyMagic:
	default:
		file.Close()
		return nil, ErrLegacy
	}
	plain, err := authenticateLegacy(file, size, header, key)
	if err != nil {
		file.Close()
		return nil, err
	}
	return &Reader{file: file, legacy: plain}, nil
}

// Read satisfies io.Reader.
func (r *Reader) Read(p []byte) (int, error) {
	if r.legacy != nil {
		if r.offset >= int64(len(r.legacy)) {
			return 0, io.EOF
		}
		count := copy(p, r.legacy[r.offset:])
		r.offset += int64(count)
		return count, nil
	}
	return r.stream.Read(p)
}

// Close releases the descriptor.
func (r *Reader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	return r.file.Close()
}

// Describe reports the archive format ("v3" or "v2") without decrypting it.
func Describe(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	header := make([]byte, magicLen)
	if _, err := io.ReadFull(file, header); err != nil {
		return "", ErrLegacy
	}
	switch string(header) {
	case magic:
		return "v3", nil
	case legacyMagic:
		return "v2", nil
	}
	return "", ErrLegacy
}
