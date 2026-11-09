package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Update-release discovery for the blue-green panel: "檢查最新版" asks the same
// source the unattended schedule uses — the Docker Hub repository
// https://hub.docker.com/r/es94111/vidora (VIDORA_UPDATE_REPOSITORY), whose
// newest pushed allowlisted tag is admitted by the same VIDORA_UPDATE_ALLOW
// pattern as scripts/scheduled-update.sh — so the panel check, the one-click
// update and the schedule always agree on what the latest release is. A
// pinned VIDORA_DEPLOY_TARGET_IMAGE still wins as the update target (runbook §7).

const (
	defaultUpdateRepository = "es94111/vidora"
	defaultUpdateAllow      = `^v[0-9]+\.[0-9]+\.[0-9]+$`
	defaultTagsAPI          = "https://hub.docker.com/v2"
	tagPageSize             = 100
	tagPages                = 10
	tagResponseLimit        = 2 << 20
)

// updateTarget is one resolved upgrade destination: the reference the deploy
// controller should run, where it came from, and the release version it
// carries when one can be parsed from the reference.
type updateTarget struct {
	Image   string
	Source  string // "target"（VIDORA_DEPLOY_TARGET_IMAGE）或 "release"（Docker Hub 最新映像標籤）
	Version string // 1.2.3 形式；參考名稱不含版本時為空
	// ImageID 是此目標的內容 digest（sha256:…）；release 目標取自標籤清單，
	// 固定目標取自 repo@sha256:… 形式。看護端以 digest 安裝，tag 重推無法
	// 掉包（審查 B1）。
	ImageID string
}

// updateRepository is the Docker Hub repository the panel and the schedule
// check (owner/name; its page is https://hub.docker.com/r/<repository>).
func (s *Service) updateRepository() string {
	if repository := strings.TrimSpace(s.env("VIDORA_UPDATE_REPOSITORY")); repository != "" {
		return repository
	}
	return defaultUpdateRepository
}

// latestRelease resolves the newest allowlisted tag to its image reference.
// The tag must pass the allowlist before it is used anywhere — the same
// admission rule as the schedule.
func (s *Service) latestRelease(ctx context.Context) (updateTarget, error) {
	repository := s.updateRepository()
	allow := strings.TrimSpace(s.env("VIDORA_UPDATE_ALLOW"))
	if allow == "" {
		allow = defaultUpdateAllow
	}
	pattern, err := regexp.Compile(allow)
	if err != nil {
		return updateTarget{}, fmt.Errorf("VIDORA_UPDATE_ALLOW 規則無效：%w", err)
	}
	base := strings.TrimSuffix(strings.TrimSpace(s.env("VIDORA_UPDATE_TAGS_API")), "/")
	if base == "" {
		base = defaultTagsAPI
	}
	tag, digest, err := fetchLatestTag(ctx, base, repository, pattern)
	if err != nil {
		return updateTarget{}, err
	}
	return updateTarget{Image: repository + ":" + tag, Source: "release", Version: imageVersion(tag), ImageID: digest}, nil
}

// fetchLatestTag walks the repository's Docker Hub tag listing and returns
// the allowlisted tag with the newest last_updated (the tag name breaks
// ties). The timestamps compare as the fixed-format strings the registry
// serves — the same ordering scripts/scheduled-update.sh applies — so the
// panel and the schedule always pick the same tag. Only the name and
// last_updated fields are trusted; every response is bounded before parse,
// and pages are addressed by number instead of following the registry's
// next links.
func fetchLatestTag(ctx context.Context, base, repository string, allow *regexp.Regexp) (string, string, error) {
	found := false
	bestName, bestUpdated, bestDigest := "", "", ""
	for page := 1; page <= tagPages; page++ {
		address := fmt.Sprintf("%s/repositories/%s/tags/?page_size=%d&page=%d",
			base, repository, tagPageSize, page)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return "", "", err
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("User-Agent", "vidora-update-check")
		client := &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		response, err := client.Do(request)
		if err != nil {
			return "", "", fmt.Errorf("連線映像標籤服務失敗：%w", err)
		}
		if response.StatusCode != http.StatusOK {
			io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			return "", "", fmt.Errorf("映像標籤服務回應 %d", response.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, tagResponseLimit+1))
		response.Body.Close()
		if err != nil || len(raw) > tagResponseLimit {
			return "", "", fmt.Errorf("映像標籤回應無法讀取")
		}
		payload := struct {
			Next    *string `json:"next"`
			Results []struct {
				Name        string `json:"name"`
				LastUpdated string `json:"last_updated"`
				Digest      string `json:"digest"`
			} `json:"results"`
		}{}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return "", "", fmt.Errorf("映像標籤回應無法解析")
		}
		for _, entry := range payload.Results {
			name := strings.TrimSpace(entry.Name)
			if name == "" {
				continue
			}
			found = true
			if !allow.MatchString(name) {
				continue
			}
			if bestName == "" || entry.LastUpdated > bestUpdated ||
				(entry.LastUpdated == bestUpdated && name > bestName) {
				bestName, bestUpdated = name, entry.LastUpdated
				bestDigest = strings.TrimSpace(entry.Digest)
			}
		}
		if payload.Next == nil || *payload.Next == "" || len(payload.Results) == 0 {
			break
		}
	}
	if !found {
		return "", "", fmt.Errorf("映像標籤回應不含任何標籤")
	}
	if bestName == "" {
		return "", "", fmt.Errorf("映像標籤皆不在允許版本集")
	}
	return bestName, bestDigest, nil
}

// resolveUpdateTarget picks the upgrade destination the panel checks and
// updates to: the pinned VIDORA_DEPLOY_TARGET_IMAGE when configured,
// otherwise the discovered latest tag.
func (s *Service) resolveUpdateTarget(ctx context.Context) (updateTarget, error) {
	if pinned := strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE")); pinned != "" {
		return updateTarget{Image: pinned, Source: "target", Version: imageVersion(pinned), ImageID: pinnedImageID(pinned)}, nil
	}
	return s.latestRelease(ctx)
}

// installTarget is the reference an install run deploys: the pinned target,
// else the checked destination (so the update lands on exactly what the
// administrator saw), else a fresh discovery.
// pinnedImageID extracts the content digest from a pinned repo@sha256:…
// reference (審查 B1).
func pinnedImageID(pinned string) string {
	if at := strings.LastIndexByte(pinned, '@'); at >= 0 && updateImagePattern.MatchString(pinned[at+1:]) {
		return pinned[at+1:]
	}
	return ""
}

func (s *Service) installTarget(ctx context.Context) (string, error) {
	if pinned := strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE")); pinned != "" {
		return pinned, nil
	}
	s.deployMu.Lock()
	checked := s.deployChecked
	s.deployMu.Unlock()
	if checked != nil {
		return checked.Target.Image, nil
	}
	target, err := s.latestRelease(ctx)
	if err != nil {
		return "", err
	}
	return target.Image, nil
}

var releaseVersionPattern = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)$`)

// imageVersion extracts the 1.2.3 release version from a tag or reference
// (repo:v1.2.3, v1.2.3, 1.2.3); digest forms carry no version and return "".
func imageVersion(reference string) string {
	candidate := reference
	if at := strings.LastIndexAny(candidate, ":@"); at >= 0 {
		candidate = candidate[at+1:]
	}
	if match := releaseVersionPattern.FindStringSubmatch(candidate); match != nil {
		return match[1]
	}
	return ""
}

// targetAvailable reports whether the target is different from what runs.
// Versioned references compare by release version (robust across tags and
// digests); unversioned ones fall back to reference identity against the
// image the journal reports as deployed.
func targetAvailable(target updateTarget, runningVersion, deployedImage string) bool {
	if target.Version != "" {
		if running := imageVersion(runningVersion); running != "" {
			return target.Version != running
		}
	}
	return target.Image != deployedImage
}
