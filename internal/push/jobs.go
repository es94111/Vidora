package push

import (
	"context"
	"log/slog"
	"strings"

	"github.com/es94111/vidora/internal/store"
)

// maxTitleRunes bounds the video title shown on the lock screen.
const maxTitleRunes = 80

// FinishedJob is the part of a settled job row the notifier looks at.
type FinishedJob struct {
	Kind    string
	Status  string
	VideoID string
	JobID   string
	// AutoProcess is false for an import that was only asked to download:
	// such a pipeline never transcribes, so it never notifies.
	AutoProcess bool
}

// Notifies reports whether a finished job should alert its owner: only a
// transcription — a re-transcribe, or the full pipeline an import starts with
// processing on — that completed or failed. Cancellations are the user's own
// doing.
func (j FinishedJob) Notifies() bool {
	switch j.Kind {
	case "transcribe":
	case "pipeline":
		if !j.AutoProcess {
			return false
		}
	default:
		return false
	}
	return j.Status == "completed" || j.Status == "failed"
}

// ForJob builds the alert for a finished job, or ok=false when the job does
// not notify.
func ForJob(job FinishedJob, title string) (Notification, bool) {
	if !job.Notifies() || job.VideoID == "" {
		return Notification{}, false
	}
	videoID, jobID, status := job.VideoID, job.JobID, job.Status
	title = clipRunes(strings.TrimSpace(title), maxTitleRunes)
	if title == "" {
		title = "未命名影片"
	}
	notification := Notification{
		ThreadID: videoID,
		Data:     map[string]string{"video_id": videoID, "job_id": jobID},
	}
	if status == "completed" {
		notification.Title = "轉錄完成"
		notification.Body = "《" + title + "》的字幕已可查看"
	} else {
		notification.Title = "轉錄失敗"
		notification.Body = "《" + title + "》處理失敗，請開啟 Vidora 查看"
	}
	return notification, true
}

func clipRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}

// Sender is the delivery seam the notifier uses; *Client implements it.
type Sender interface {
	Send(ctx context.Context, deviceToken, environment string, notification Notification) (Result, error)
}

// Notifier fans one alert out to every registered phone of an account.
type Notifier struct {
	Sender Sender
	Store  *store.Store
	Logger *slog.Logger
}

// Notify delivers to each device in turn. Tokens APNs reports as gone are
// forgotten; other failures are logged and dropped — never retried.
func (n *Notifier) Notify(ctx context.Context, owner string, notification Notification) {
	if n == nil || n.Sender == nil || n.Store == nil || owner == "" {
		return
	}
	devices, err := n.Store.PushDevicesFor(ctx, owner)
	if err != nil {
		n.logger().Warn("無法讀取推播裝置", "error", err)
		return
	}
	for _, device := range devices {
		result, err := n.Sender.Send(ctx, device.Token, device.Environment, notification)
		if err != nil {
			n.logger().Warn("推播傳送失敗", "environment", device.Environment, "error", err)
			continue
		}
		if result.Status == 200 {
			continue
		}
		if result.Gone() {
			_, _ = n.Store.ForgetPushDevice(ctx, device.Token)
			continue
		}
		n.logger().Warn("APNs 拒絕推播", "status", result.Status, "reason", result.Reason)
	}
}

func (n *Notifier) logger() *slog.Logger {
	if n.Logger != nil {
		return n.Logger
	}
	return slog.New(slog.DiscardHandler)
}
