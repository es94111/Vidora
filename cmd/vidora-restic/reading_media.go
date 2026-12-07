package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
)

// A successful receipt is written before the audio. For a pending attempt,
// save a complete pair or leave both out. A standalone failure receipt or an
// older receipt needed only for metering does not require an audio object.
func completeReadingMedia(stage string, required map[string]bool, optional []string, objects []mediaObject) ([]mediaObject, error) {
	if len(optional) == 0 {
		return objects, nil
	}
	staged := make(map[string]mediaObject, len(objects))
	for _, object := range objects {
		staged[object.Key] = object
	}
	omitted := map[string]bool{}
	for _, receiptKey := range optional {
		audioKey, isReceipt := strings.CutSuffix(receiptKey, ".json")
		published, tracksAudio := required[audioKey]
		if !isReceipt || !tracksAudio || !strings.HasPrefix(receiptKey, store.ReadingSpeechMediaDir) {
			continue
		}
		audio, haveAudio := staged[audioKey]
		metadata, haveReceipt := staged[receiptKey]
		if !haveReceipt {
			if haveAudio && !published {
				omitted[audioKey] = true
			}
			continue
		}
		var receipt readingvoice.SavedReceipt
		valid := false
		if metadata.Size <= readingvoice.MaxSavedReceiptBytes {
			raw, err := os.ReadFile(filepath.Join(stage, "media", filepath.FromSlash(receiptKey)))
			if err != nil {
				return nil, err
			}
			valid = json.Unmarshal(raw, &receipt) == nil
		}
		if valid && receipt.FailureCode == "" && haveAudio && audio.Size == receipt.Size && audio.SHA256 == receipt.SHA256 {
			continue
		}
		if !valid || receipt.FailureCode == "" {
			omitted[receiptKey] = true
		}
		if haveAudio && !published {
			omitted[audioKey] = true
		}
	}
	if len(omitted) > 0 {
		slog.Info("略過尚未配對或不完整的朗讀暫存物件", "objects", len(omitted))
	}
	kept := objects[:0]
	for _, object := range objects {
		if omitted[object.Key] {
			if err := os.Remove(filepath.Join(stage, "media", filepath.FromSlash(object.Key))); err != nil {
				return nil, err
			}
			continue
		}
		kept = append(kept, object)
	}
	return kept, nil
}
