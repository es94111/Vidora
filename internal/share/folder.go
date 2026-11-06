package share

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

var errMailUnavailable = newError(StatusUnavailable,
	"SMTP 尚未設定完成；分享內容已保留，未嘗試寄信。")

// NotifyFolderChanges emails the selected change records to the selected
// recipients.
//
// The notification audience may never exceed the viewing audience: when the
// link names an allowlist, every recipient must already be on it. An empty
// allowlist is an open link, where the owner may address anyone.
//
// Every event/recipient pair is claimed as "attempted" before SMTP runs, and an
// attempt that fails is recorded as "unknown" rather than retried: the server may
// have accepted DATA before the connection broke, so a resend would duplicate
// mail the owner cannot unsend.
func (s *Service) NotifyFolderChanges(ctx context.Context, folderID, shareID, owner string,
	payload map[string]any) (map[string]any, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	ids, err := changeIDs(payload["change_ids"])
	if err != nil {
		return nil, err
	}
	recipients, err := recipientList(payload["recipients"])
	if err != nil {
		return nil, err
	}
	now := s.now()
	type job struct {
		recipient string
		changes   []row
	}
	jobs := make([]job, 0, len(recipients))
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		current, found, err := queryOne(ctx, tx,
			"SELECT * FROM video_shares WHERE id = ? AND folder_id = ? AND owner = ?",
			shareID, folderID, owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		// Enforced here, inside the transaction and before any delivery row is
		// claimed, so a settings change cannot widen the audience mid-request
		// and the SMTP relay can only be aimed at addresses the share trusts.
		if allowed, ok := decodeEmails(textOf(current["allowed_emails_json"])); ok && len(allowed) > 0 {
			vetted := make(map[string]bool, len(allowed))
			for _, address := range allowed {
				vetted[strings.ToLower(address)] = true
			}
			for _, recipient := range recipients {
				if !vetted[recipient] {
					return newError(StatusBadRequest, "通知收件者必須是此分享的指定觀看者。")
				}
			}
		}
		changes := make([]row, 0, len(ids))
		for _, changeID := range ids {
			change, ok, err := queryOne(ctx, tx,
				"SELECT id, action FROM share_content_changes WHERE id = ? AND share_id = ?",
				changeID, shareID)
			if err != nil {
				return err
			}
			if !ok {
				return newError(StatusBadRequest, "變更紀錄不屬於此分享。")
			}
			change["key"] = fmt.Sprint(change["id"])
			changes = append(changes, change)
			previous, err := queryRowsIn(ctx, tx,
				"SELECT recipient FROM share_change_deliveries WHERE change_id = ?", changeID)
			if err != nil {
				return err
			}
			seen := make(map[string]bool, len(previous)+len(recipients))
			for _, entry := range previous {
				seen[textOf(entry["recipient"])] = true
			}
			for _, recipient := range recipients {
				seen[recipient] = true
			}
			if len(seen) > 20 {
				return newError(StatusBadRequest, "每筆變更最多通知 20 位不同收件者。")
			}
		}
		for _, recipient := range recipients {
			pending := make([]row, 0, len(changes))
			for _, change := range changes {
				delivered, found, err := queryOne(ctx, tx,
					"SELECT 1 AS present FROM share_change_deliveries WHERE change_id = ? AND recipient = ?",
					change["id"], recipient)
				if err != nil {
					return err
				}
				if !found || delivered == nil {
					pending = append(pending, change)
				}
			}
			if len(pending) == 0 {
				continue
			}
			// Resolved per recipient, exactly like the Python version, so a
			// request with nothing left to send never fails on SMTP config.
			if s.mail == nil {
				return errMailUnavailable
			}
			for _, change := range pending {
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO share_change_deliveries(change_id, recipient, status, attempted_at) "+
						"VALUES (?, ?, 'attempted', ?)", change["id"], recipient, now); err != nil {
					return err
				}
			}
			jobs = append(jobs, job{recipient: recipient, changes: pending})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, pending := range jobs {
		added := 0
		for _, change := range pending.changes {
			if textOf(change["action"]) == "added" {
				added++
			}
		}
		removed := len(pending.changes) - added
		body := fmt.Sprintf("分享者已更新 Vidora 分享內容。\n分享識別碼：%s\n"+
			"本次通知：新增 %d 部、移除 %d 部影片。\n"+
			"請使用分享者先前提供的連結查看目前可觀看內容。\n"+
			"此通知不授予觀看權限，也不代表訂閱後續通知。\n", shareID, added, removed)
		status := "sent"
		if err := s.mail.Send(pending.recipient, "Vidora 分享內容變更提醒", body); err != nil {
			status = "unknown"
		}
		err := s.transaction(ctx, func(tx *sql.Tx) error {
			for _, change := range pending.changes {
				if _, err := tx.ExecContext(ctx,
					"UPDATE share_change_deliveries SET status = ? WHERE change_id = ? AND recipient = ?",
					status, change["id"], pending.recipient); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	results := make([]map[string]any, 0, len(recipients)*len(ids))
	for _, recipient := range recipients {
		for _, changeID := range ids {
			delivery, found, err := queryOne(ctx, s.store.DB(),
				"SELECT status FROM share_change_deliveries WHERE change_id = ? AND recipient = ?",
				changeID, recipient)
			if err != nil {
				return nil, err
			}
			status := "unknown"
			if found {
				status = textOf(delivery["status"])
			}
			results = append(results, map[string]any{
				"change_id": changeID,
				"recipient": recipient,
				"status":    status,
			})
		}
	}
	return map[string]any{"deliveries": results, "content_saved": true}, nil
}

// changeIDs validates the requested change records: between one and a hundred
// distinct positive integers.
func changeIDs(value any) ([]int64, error) {
	items, ok := sliceOf(value)
	if !ok || len(items) < 1 || len(items) > 100 {
		return nil, newError(StatusBadRequest, "請選取 1–100 筆不重複的內容變更。")
	}
	seen := make(map[int64]bool, len(items))
	result := make([]int64, 0, len(items))
	for _, item := range items {
		changeID, ok := integer(item)
		if !ok || changeID < 1 || seen[changeID] {
			return nil, newError(StatusBadRequest, "請選取 1–100 筆不重複的內容變更。")
		}
		seen[changeID] = true
		result = append(result, changeID)
	}
	return result, nil
}

// recipientList validates and normalises the addressees: one to twenty distinct
// mailboxes, sorted so the delivery rows are deterministic.
func recipientList(value any) ([]string, error) {
	items, ok := sliceOf(value)
	if !ok || len(items) < 1 || len(items) > 20 {
		return nil, newError(StatusBadRequest, "請明確指定 1–20 位通知收件者。")
	}
	seen := make(map[string]bool, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		address, err := Email(item)
		if err != nil {
			return nil, err
		}
		if seen[address] {
			continue
		}
		seen[address] = true
		result = append(result, address)
	}
	sort.Strings(result)
	return result, nil
}

// SetMailer installs the outbound transport. A nil mailer keeps every send path
// closed with the 503 the Python version raises without SMTP settings.
func (s *Service) SetMailer(mailer Mailer) { s.mail = mailer }

// sliceOf accepts a decoded JSON array and nothing else.
func sliceOf(value any) ([]any, bool) {
	items, ok := value.([]any)
	return items, ok
}
