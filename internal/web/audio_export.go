package web

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/store"
)

const (
	messageAudioExportBadFormat     = "音訊輸出格式只支援 MP3 或 M4A（AAC 音訊）。"
	messageAudioExportNoMedia       = "請先上傳影片檔案，再匯出音訊。"
	messageAudioExportNoAudio       = "這部影片沒有可匯出的音訊軌。"
	messageAudioExportNeedsFFmpeg   = "音訊匯出需要安裝 FFmpeg。"
	messageAudioExportNeedsFFprobe  = "音訊匯出需要安裝 FFprobe。"
	messageAudioExportEmptyOutput   = "FFmpeg 未產生可用的音訊輸出。"
	messageAudioExportBadFields     = "音訊匯出只接受 kind 與 format 欄位。"
	messageAudioExportFormatMissing = "請選擇 MP3 或 M4A（AAC 音訊）格式。"
)

const audioExportFilenameLabel = "-音訊"

func audioExportFilename(title, extension string) string {
	return safeFilename(title + audioExportFilenameLabel + extension)
}

type audioExportFormat struct {
	name      string
	extension string
	mimeType  string
	codec     string
	encoder   string
	container string
}

var audioExportFormats = map[string]audioExportFormat{
	"mp3": {name: "mp3", extension: ".mp3", mimeType: "audio/mpeg", codec: "mp3", encoder: "libmp3lame", container: "mp3"},
	"m4a": {name: "m4a", extension: ".m4a", mimeType: "audio/mp4", codec: "aac", encoder: "aac", container: "ipod"},
}

func audioExportFormatFor(value string) (audioExportFormat, bool) {
	format, ok := audioExportFormats[value]
	return format, ok
}

func (s *Server) jobStepAudioExport(ctx context.Context, job *jobs.Context) error {
	format, ok := audioExportFormatFor(textValue(job.Params["format"]))
	if !ok {
		return errors.New(messageAudioExportBadFormat)
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New(messageAudioExportNeedsFFmpeg)
	}
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		return errors.New(messageAudioExportNeedsFFprobe)
	}

	owner := jobOwner(job)
	video, err := s.store.GetVideo(ctx, job.VideoID, owner)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	mediaKey := textValue(video["media_key"])
	if mediaKey == "" {
		return errors.New(messageAudioExportNoMedia)
	}
	storage := s.mediaStorage()
	if storage == nil {
		return errors.New("媒體儲存目前無法使用。")
	}
	if err := report(ctx, job, "準備音訊匯出", progressOf(5), "正在檢查影片音訊軌。"); err != nil {
		return err
	}

	dir, cleanup, err := s.jobTempDir("vidora-audio-export-")
	if err != nil {
		return err
	}
	defer cleanup()
	source := filepath.Join(dir, "source"+audioSourceExtension(textValue(video["filename"])))
	output := filepath.Join(dir, "audio"+format.extension)
	if err := storage.DownloadTo(mediaKey, source); err != nil {
		return errors.New("無法讀取影片檔案以匯出音訊。")
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	hasAudio, err := probeAudioTrack(ctx, ffprobePath, source)
	if err != nil {
		return err
	}
	if !hasAudio {
		return errors.New(messageAudioExportNoAudio)
	}
	if err := report(ctx, job, "轉碼音訊", progressOf(15), fmt.Sprintf("正在轉成 %s 音訊。", strings.ToUpper(format.name))); err != nil {
		return err
	}
	if err := encodeAudio(ctx, job, ffmpegPath, source, output, format, numberOf(video["duration_ms"])); err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	checksum, size, err := checksumFile(output)
	if err != nil {
		return errors.New("音訊轉碼完成，但無法讀取輸出檔案。")
	}
	if size == 0 {
		return errors.New(messageAudioExportEmptyOutput)
	}
	key, err := media.NewKey(job.VideoID, "audio-export"+format.extension)
	if err != nil {
		return err
	}
	storageKey := "export/" + key
	assetID := ""
	resultMarked := false
	keepOutput := false
	defer func() {
		if keepOutput {
			return
		}
		if resultMarked {
			_, _ = job.MarkResult(context.Background(), nil)
		}
		if assetID != "" {
			_ = s.store.DeleteAudioExportAsset(context.Background(), job.VideoID, assetID, owner)
		}
		_ = storage.Delete(storageKey)
	}()
	if err := job.Check(ctx); err != nil {
		return err
	}
	if _, err := storage.Save(storageKey, output, format.mimeType); err != nil {
		return errors.New("無法儲存音訊匯出檔案。")
	}
	asset, err := s.store.AddMediaAsset(ctx, store.MediaAssetInput{
		VideoID: job.VideoID, StorageKey: storageKey, Owner: owner, Purpose: "export",
		MimeType: format.mimeType, SizeBytes: size, DurationMs: numberOf(video["duration_ms"]),
		Codec: format.codec, Checksum: checksum,
	})
	if err != nil {
		return err
	}
	if asset == nil {
		return errors.New("影片已不存在。")
	}
	assetID = textValue(asset["id"])
	if assetID == "" {
		return errors.New("無法記錄音訊匯出檔案。")
	}
	if _, err := job.MarkResult(ctx, &assetID); err != nil {
		return err
	}
	resultMarked = true
	if err := job.Check(ctx); err != nil {
		return err
	}
	filename := audioExportFilename(textValue(video["title"]), format.extension)
	if err := report(ctx, job, "音訊匯出完成", progressOf(100), fmt.Sprintf("已產生「%s」。", filename)); err != nil {
		return err
	}
	keepOutput = true
	return nil
}

func audioSourceExtension(filename string) string {
	extension := strings.ToLower(filepath.Ext(filepath.Base(strings.TrimSpace(filename))))
	if len(extension) < 2 || len(extension) > 12 {
		return ".mp4"
	}
	for _, char := range extension[1:] {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') {
			return ".mp4"
		}
	}
	return extension
}

func audioProbeArgs(source string) []string {
	return []string{
		"-v", "error", "-select_streams", "a:0", "-show_entries", "stream=codec_type", "-of", "csv=p=0",
		"-protocol_whitelist", "file,pipe", source,
	}
}

func audioEncodeArgs(source, output string, format audioExportFormat) []string {
	return []string{
		"-v", "error", "-nostdin", "-y", "-protocol_whitelist", "file,pipe", "-i", source,
		"-map", "0:a:0", "-vn", "-sn", "-dn",
		"-c:a", format.encoder, "-b:a", "192k", "-progress", "pipe:1", "-nostats", "-f", format.container, output,
	}
}

func probeAudioTrack(ctx context.Context, ffprobePath, source string) (bool, error) {
	if ffprobePath == "" {
		return false, errors.New(messageAudioExportNeedsFFprobe)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := exec.CommandContext(probeCtx, ffprobePath, audioProbeArgs(source)...)
	output, err := command.Output()
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			return false, errors.New("檢查影片音訊軌逾時。")
		}
		return false, errors.New("無法讀取影片的音訊軌。")
	}
	return strings.TrimSpace(string(output)) == "audio", nil
}

func encodeAudio(ctx context.Context, job *jobs.Context, ffmpegPath, source, output string,
	format audioExportFormat, durationMS int64) error {
	if ffmpegPath == "" {
		return errors.New(messageAudioExportNeedsFFmpeg)
	}
	processCtx, cancel := context.WithTimeout(ctx, audioExportTimeout(durationMS))
	defer cancel()
	command := exec.CommandContext(processCtx, ffmpegPath, audioEncodeArgs(source, output, format)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return errors.New("無法啟動 FFmpeg 音訊轉碼。")
	}
	stderr := &cappedAudioStderr{limit: 16 * 1024}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return fmt.Errorf("無法啟動 FFmpeg 音訊轉碼：%w", err)
	}

	monitorStop := make(chan struct{})
	monitorDone := make(chan struct{})
	monitorErrors := make(chan error, 1)
	go func() {
		defer close(monitorDone)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-monitorStop:
				return
			case <-processCtx.Done():
				return
			case <-ticker.C:
				if checkErr := job.Check(ctx); checkErr != nil {
					select {
					case monitorErrors <- checkErr:
					default:
					}
					cancel()
					return
				}
			}
		}
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	lastProgress := 15
	var progressErr error
	for scanner.Scan() {
		progress, ok := audioProgress(scanner.Text(), durationMS)
		if !ok || progress < lastProgress+3 {
			continue
		}
		if err := report(ctx, job, "轉碼音訊", progressOf(progress), "正在轉碼音訊輸出。"); err != nil {
			progressErr = err
			cancel()
			break
		}
		lastProgress = progress
	}
	scanErr := scanner.Err()
	waitErr := command.Wait()
	close(monitorStop)
	timedOut := errors.Is(processCtx.Err(), context.DeadlineExceeded)
	cancel()
	<-monitorDone
	select {
	case monitorErr := <-monitorErrors:
		return monitorErr
	default:
	}
	if progressErr != nil {
		return progressErr
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	if timedOut {
		return errors.New("音訊匯出超過處理時限。")
	}
	if scanErr != nil {
		return fmt.Errorf("讀取 FFmpeg 轉碼進度失敗：%w", scanErr)
	}
	if waitErr != nil {
		detail := strings.TrimSpace(stderr.String())
		detail = strings.ReplaceAll(detail, source, "影片檔")
		detail = strings.ReplaceAll(detail, output, "音訊輸出檔")
		if detail == "" {
			return errors.New("FFmpeg 音訊轉碼失敗。")
		}
		return fmt.Errorf("FFmpeg 音訊轉碼失敗：%s", detail)
	}
	return nil
}

func audioProgress(line string, durationMS int64) (int, bool) {
	key, value, ok := strings.Cut(line, "=")
	if !ok || (key != "out_time_ms" && key != "out_time_us") || durationMS <= 0 {
		return 0, false
	}
	elapsedMicros, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || elapsedMicros <= 0 {
		return 0, false
	}
	ratio := float64(elapsedMicros) / (float64(durationMS) * 1000)
	progress := 15 + int(ratio*70)
	if progress > 85 {
		progress = 85
	}
	return progress, true
}

func audioExportTimeout(durationMS int64) time.Duration {
	const maxTimeout = 6 * time.Hour
	if durationMS <= 0 {
		return 2 * time.Minute
	}
	maxDurationMS := int64((maxTimeout - time.Minute) / (4 * time.Millisecond))
	if durationMS > maxDurationMS {
		return maxTimeout
	}
	timeout := time.Duration(durationMS)*4*time.Millisecond + time.Minute
	if timeout < 2*time.Minute {
		return 2 * time.Minute
	}
	return timeout
}

func checksumFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), info.Size(), nil
}

type cappedAudioStderr struct {
	buffer []byte
	limit  int
}

func (b *cappedAudioStderr) Write(value []byte) (int, error) {
	originalLength := len(value)
	remaining := b.limit - len(b.buffer)
	if remaining > 0 {
		if len(value) > remaining {
			value = value[:remaining]
		}
		b.buffer = append(b.buffer, value...)
	}
	return originalLength, nil
}

func (b *cappedAudioStderr) String() string { return string(b.buffer) }
