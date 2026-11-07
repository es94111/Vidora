package deploy

import (
	"fmt"

	"github.com/es94111/vidora/internal/compat"
)

// CheckVerdict is the compatibility gate result (plan §3.3): an unattended
// update only proceeds on an explicit OK.
type CheckVerdict struct {
	OK   bool
	Note string
}

// Check compares the running manifest with the target image's manifest under
// the first-release rules: the schema window must be unchanged, and the API
// and checkpoint contracts must match exactly. Expand-contract releases widen
// these rules later; until then an unknown target is refused, never assumed.
func Check(current, target *compat.Manifest) CheckVerdict {
	if target == nil {
		return CheckVerdict{OK: false, Note: "目標映像沒有可讀取的相容性 manifest，拒絕自動更新"}
	}
	if current == nil {
		return CheckVerdict{OK: false, Note: "無法取得現役的相容性 manifest，拒絕自動更新"}
	}
	if target.Schema != current.Schema {
		return CheckVerdict{OK: false, Note: fmt.Sprintf(
			"schema 範圍不同（現役 %d..%d、目標 %d..%d），需走維護流程",
			current.Schema.Min, current.Schema.Max, target.Schema.Min, target.Schema.Max)}
	}
	if target.APIContract != current.APIContract {
		return CheckVerdict{OK: false, Note: fmt.Sprintf(
			"API contract 不同（現役 %d、目標 %d），舊前端相容性未驗證",
			current.APIContract, target.APIContract)}
	}
	if target.Checkpoint != current.Checkpoint {
		return CheckVerdict{OK: false, Note: fmt.Sprintf(
			"checkpoint 版本不同（現役 %d、目標 %d），工作續跑相容性未驗證",
			current.Checkpoint, target.Checkpoint)}
	}
	return CheckVerdict{OK: true, Note: fmt.Sprintf(
		"schema %d..%d、api_contract %d、checkpoint %d 全部相符",
		target.Schema.Min, target.Schema.Max, target.APIContract, target.Checkpoint)}
}

// LoadManifest reads compat.json out of an image without booting it.
func LoadManifest(engine Engine, image string) (*compat.Manifest, error) {
	raw, err := engine.ReadImageFile(image, "/usr/local/share/vidora/compat.json")
	if err != nil {
		return nil, err
	}
	manifest, err := compat.Decode(raw)
	if err != nil {
		return nil, err
	}
	return manifest, nil
}
