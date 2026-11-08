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
// source the unattended schedule uses — the GitHub "latest release" of
// VIDORA_UPDATE_REPOSITORY, admitted by the same VIDORA_UPDATE_ALLOW pattern
// as scripts/scheduled-update.sh — so the panel check, the one-click update
// and the schedule always agree on what the latest release is. A pinned
// VIDORA_DEPLOY_TARGET_IMAGE still wins as the update target (runbook §7).

const (
	defaultUpdateRepository = "es94111/vidora"
	defaultUpdateAllow      = `^v[0-9]+\.[0-9]+\.[0-9]+$`
	defaultReleasesAPI      = "https://api.github.com"
	releaseResponseLimit    = 256 << 10
)

// updateTarget is one resolved upgrade destination: the reference the deploy
// controller should run, where it came from, and the release version it
// carries when one can be parsed from the reference.
type updateTarget struct {
	Image   string
	Source  string // "target"（VIDORA_DEPLOY_TARGET_IMAGE）或 "release"（GitHub 最新發行版）
	Version string // 1.2.3 形式；參考名稱不含版本時為空
}

// latestRelease resolves the newest allowlisted release to its image
// reference. The tag must pass the allowlist before it is used anywhere —
// the same admission rule as the schedule.
func (s *Service) latestRelease(ctx context.Context) (updateTarget, error) {
	repository := strings.TrimSpace(s.env("VIDORA_UPDATE_REPOSITORY"))
	if repository == "" {
		repository = defaultUpdateRepository
	}
	allow := strings.TrimSpace(s.env("VIDORA_UPDATE_ALLOW"))
	if allow == "" {
		allow = defaultUpdateAllow
	}
	pattern, err := regexp.Compile(allow)
	if err != nil {
		return updateTarget{}, fmt.Errorf("VIDORA_UPDATE_ALLOW 規則無效：%w", err)
	}
	base := strings.TrimSuffix(strings.TrimSpace(s.env("VIDORA_UPDATE_RELEASES_API")), "/")
	if base == "" {
		base = defaultReleasesAPI
	}
	tag, err := fetchLatestReleaseTag(ctx, base, repository)
	if err != nil {
		return updateTarget{}, err
	}
	if !pattern.MatchString(tag) {
		return updateTarget{}, fmt.Errorf("最新發行版本 %s 不在允許版本集", tag)
	}
	return updateTarget{Image: repository + ":" + tag, Source: "release", Version: imageVersion(tag)}, nil
}

// fetchLatestReleaseTag reads tag_name from the repository's "latest release"
// document. Only the one field is trusted; the body is bounded before parse.
func fetchLatestReleaseTag(ctx context.Context, base, repository string) (string, error) {
	address := base + "/repos/" + repository + "/releases/latest"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "vidora-update-check")
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("連線發行版本服務失敗：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		return "", fmt.Errorf("發行版本服務回應 %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, releaseResponseLimit+1))
	if err != nil || len(raw) > releaseResponseLimit {
		return "", fmt.Errorf("發行版本回應無法讀取")
	}
	payload := struct {
		TagName string `json:"tag_name"`
	}{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", fmt.Errorf("發行版本回應無法解析")
	}
	tag := strings.TrimSpace(payload.TagName)
	if tag == "" {
		return "", fmt.Errorf("發行版本回應缺少 tag_name")
	}
	return tag, nil
}

// resolveUpdateTarget picks the upgrade destination the panel checks and
// updates to: the pinned VIDORA_DEPLOY_TARGET_IMAGE when configured,
// otherwise the discovered latest release.
func (s *Service) resolveUpdateTarget(ctx context.Context) (updateTarget, error) {
	if pinned := strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE")); pinned != "" {
		return updateTarget{Image: pinned, Source: "target", Version: imageVersion(pinned)}, nil
	}
	return s.latestRelease(ctx)
}

// installTarget is the reference an install run deploys: the pinned target,
// else the checked destination (so the update lands on exactly what the
// administrator saw), else a fresh discovery.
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
