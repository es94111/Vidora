// Package access ports vidora/access.py: deployment roles, capabilities and the
// redaction rules applied to operator-facing records.
//
// It is deliberately dependency-free so both the auth and account packages can
// build on it without an import cycle.
package access

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// RoleEnvironments maps a role to the environment variable that grants it.
var RoleEnvironments = map[string]string{
	"admin":    "VIDORA_ADMIN_EMAILS",
	"operator": "VIDORA_OPERATOR_EMAILS",
	"viewer":   "VIDORA_VIEWER_EMAILS",
}

// roleOrder fixes iteration order so Role() is deterministic, matching the
// insertion order of ROLE_ENVIRONMENTS in Python (admin first).
var roleOrder = []string{"admin", "operator", "viewer"}

// readCapabilities is the set every role can read.
var readCapabilities = []string{
	"overview.read", "users.read", "services.read", "usage.read", "errors.read",
	"audit.read", "jobs.read", "health.read", "alerts.read", "costs.read", "quality.read",
}

// operatorOnly are granted on top of the read set.
var operatorOnly = []string{"users.write", "jobs.write", "errors.write", "alerts.ack", "logs.read"}

// adminOnly are granted on top of the operator set.
var adminOnly = []string{
	"exports.read", "feedback.read", "services.write", "keys.read", "keys.write", "settings.read",
	"settings.write", "backups.read", "backups.write", "pricing.read", "pricing.write",
	"budgets.read", "budgets.write", "updates.read", "updates.write",
}

var roleCapabilities = buildRoleCapabilities()

func buildRoleCapabilities() map[string]map[string]bool {
	read := setOf(readCapabilities)
	operator := union(read, setOf(operatorOnly))
	admin := union(operator, setOf(adminOnly))
	return map[string]map[string]bool{"viewer": read, "operator": operator, "admin": admin}
}

func setOf(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

func union(base, extra map[string]bool) map[string]bool {
	result := make(map[string]bool, len(base)+len(extra))
	for key := range base {
		result[key] = true
	}
	for key := range extra {
		result[key] = true
	}
	return result
}

// emails returns the allowlisted addresses for one role.
func emails(role string) map[string]bool {
	name, ok := RoleEnvironments[role]
	if !ok {
		return map[string]bool{}
	}
	result := map[string]bool{}
	for _, value := range strings.Split(os.Getenv(name), ",") {
		if trimmed := strings.ToLower(strings.TrimSpace(value)); trimmed != "" {
			result[trimmed] = true
		}
	}
	return result
}

// Emails is the allowlisted addresses for one deployment role. The admin port
// needs it to protect staff accounts from edits that only the environment may
// make.
func Emails(role string) map[string]bool { return emails(role) }

// StaffEmails is the union of every role's allowlist.
func StaffEmails() map[string]bool {
	result := map[string]bool{}
	for _, role := range roleOrder {
		for email := range emails(role) {
			result[email] = true
		}
	}
	return result
}

// Role returns the first role that lists the address, or "" for none.
func Role(email string) string {
	needle := strings.ToLower(strings.TrimSpace(email))
	if needle == "" {
		return ""
	}
	for _, role := range roleOrder {
		if emails(role)[needle] {
			return role
		}
	}
	return ""
}

// Capabilities lists a role's grants in sorted order.
func Capabilities(email string) []string {
	grants, ok := roleCapabilities[Role(email)]
	if !ok {
		return []string{}
	}
	result := make([]string, 0, len(grants))
	for capability := range grants {
		result = append(result, capability)
	}
	sort.Strings(result)
	return result
}

// Can reports whether an address holds one capability.
func Can(email, capability string) bool {
	return roleCapabilities[Role(email)][capability]
}

var (
	userSharesPattern     = regexp.MustCompile(`^users/[^/]+/shares$`)
	jobLogsPattern        = regexp.MustCompile(`^jobs/[^/]+/logs$`)
	exportPattern         = regexp.MustCompile(`^export/(usage|errors|audit)$`)
	backupDownloadPattern = regexp.MustCompile(`^backups/[^/]+/download$`)
	backupSecretsPattern  = regexp.MustCompile(`^backups/secrets-manifest$`)
	backupCheckPattern    = regexp.MustCompile(`^backups/secrets-manifest/check$`)
	shareRevokePattern    = regexp.MustCompile(`^users/[^/]+/shares/[^/]+/revoke$`)
	revokeSessionsPattern = regexp.MustCompile(`^users/[^/]+/revoke-sessions$`)
	serviceTestPattern    = regexp.MustCompile(`^services/[^/]+/(test|test-transcription)$`)
	jobActionPattern      = regexp.MustCompile(`^jobs/[^/]+/(retry|cancel)$`)
	backupActionPattern   = regexp.MustCompile(`^backups/[^/]+/(validate|restore)$`)
	alertAckPattern       = regexp.MustCompile(`^alerts/[^/]+$`)
	resourceItemPattern   = regexp.MustCompile(`^(users|services|keys|errors|pricing)/[^/]+$`)
	deleteItemPattern     = regexp.MustCompile(`^(services|keys|backups|pricing)/[^/]+$`)
)

var readSuffixes = setOf([]string{
	"overview", "users", "services", "usage", "errors", "audit", "jobs", "health",
	"alerts", "costs", "quality", "keys", "backups", "pricing", "budgets", "feedback",
})

var settingsSuffixes = setOf([]string{
	"retention", "alerts/settings", "backups/settings", "login-rate-limit",
	"api-rate-limits", "transcription-retries", "web-search", "reading-tts",
	"gdrive", "gdrive/callback", "megas4", "tunnel",
})

var askPromptRoundPattern = regexp.MustCompile(`^ask-prompts/rounds/([0-9a-f-]+)$`)
var askPromptRunPattern = regexp.MustCompile(`^ask-prompts/rounds/([0-9a-f-]+)/(validate|cancel)$`)
var askPromptReviewPattern = regexp.MustCompile(`^ask-prompts/rounds/([0-9a-f-]+)/(reviewers|review)$`)

var userSavedSpeechPattern = regexp.MustCompile(`^users/([^/]+)/reading-speech$`)

// ReadingSpeechClearAccount matches an administrative owner's audio purge.
func ReadingSpeechClearAccount(suffix string) (string, bool) {
	match := userSavedSpeechPattern.FindStringSubmatch(suffix)
	if match == nil {
		return "", false
	}
	return match[1], true
}

// EndpointCapability is the default-deny mapping from an HTTP request to the
// capability it requires; "" means no capability mapping applies.
func EndpointCapability(method, suffix string) string {
	switch method {
	case "GET":
		if suffix == "restic" {
			return "backups.read"
		}
		if suffix == "ask-prompts" || askPromptRoundPattern.MatchString(suffix) {
			return "settings.read"
		}
		if suffix == "updates" {
			return "updates.read"
		}
		if readSuffixes[suffix] {
			return suffix + ".read"
		}
		if suffix == "membership/settings" {
			return "users.read"
		}
		if userSharesPattern.MatchString(suffix) {
			return "users.read"
		}
		if settingsSuffixes[suffix] {
			return "settings.read"
		}
		if suffix == "pricing/catalog" {
			return "pricing.read"
		}
		if suffix == "model-limits" {
			return "services.read"
		}
		if jobLogsPattern.MatchString(suffix) {
			return "jobs.read"
		}
		if exportPattern.MatchString(suffix) {
			return "exports.read"
		}
		if backupDownloadPattern.MatchString(suffix) {
			return "backups.read"
		}
	case "POST":
		if suffix == "restic/run" {
			return "backups.write"
		}
		if suffix == "ask-prompts/rounds" || askPromptRunPattern.MatchString(suffix) {
			return "settings.write"
		}
		if suffix == "membership/settings" {
			return "users.write"
		}
		if shareRevokePattern.MatchString(suffix) {
			return "users.write"
		}
		if suffix == "updates/check" || suffix == "updates/install" {
			return "updates.write"
		}
		switch suffix {
		case "users", "services", "keys", "backups", "pricing":
			return suffix + ".write"
		}
		if suffix == "backups/upload" {
			return "backups.write"
		}
		if backupSecretsPattern.MatchString(suffix) || backupCheckPattern.MatchString(suffix) {
			return "backups.write"
		}
		if suffix == "pricing/sync" {
			return "pricing.write"
		}
		if suffix == "retention/cleanup" {
			return "settings.write"
		}
		if suffix == "gdrive/connect" || suffix == "gdrive/disconnect" || suffix == "gdrive/sync" {
			return "settings.write"
		}
		if suffix == "megas4/test" || suffix == "megas4/backup" || suffix == "megas4/migrate" {
			return "settings.write"
		}
		if suffix == "services/models" {
			return "services.write"
		}
		for _, rule := range []struct {
			resource string
			pattern  *regexp.Regexp
		}{
			{"users", revokeSessionsPattern},
			{"services", serviceTestPattern},
			{"jobs", jobActionPattern},
			{"backups", backupActionPattern},
		} {
			if rule.pattern.MatchString(suffix) {
				return rule.resource + ".write"
			}
		}
	case "PUT":
		if suffix == "restic/schedule" {
			return "backups.write"
		}
		if suffix == "ask-prompts/active" || askPromptReviewPattern.MatchString(suffix) {
			return "settings.write"
		}
		if settingsSuffixes[suffix] {
			return "settings.write"
		}
		if suffix == "model-limits" {
			return "services.write"
		}
		if suffix == "budgets" {
			return "budgets.write"
		}
		if alertAckPattern.MatchString(suffix) {
			return "alerts.ack"
		}
		if match := resourceItemPattern.FindStringSubmatch(suffix); match != nil {
			return match[1] + ".write"
		}
	case "DELETE":
		if userSavedSpeechPattern.MatchString(suffix) {
			return "users.write"
		}
		if match := deleteItemPattern.FindStringSubmatch(suffix); match != nil {
			return match[1] + ".write"
		}
	}
	return ""
}

// MaskedEmail hides the local part of an address for read-only viewers.
func MaskedEmail(value string) string {
	if at := strings.LastIndex(value, "@"); at >= 0 {
		return "•••@" + value[at+1:]
	}
	if value == "" {
		return ""
	}
	return "•••"
}

// RedactRecords blanks identifying fields in an audit-ish payload for viewers.
func RedactRecords(result map[string]any, kind, actor string) map[string]any {
	if Role(actor) != "viewer" {
		return result
	}
	items, _ := result["items"].([]any)
	for _, entry := range items {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		for _, field := range []string{"owner", "actor", "email", "acknowledged_by"} {
			if value, present := item[field]; present {
				item[field] = MaskedEmail(textOf(value))
			}
		}
		for _, field := range []string{"error", "message", "detail", "display_name", "video_title", "target"} {
			if text := textOf(item[field]); text != "" {
				item[field] = "（唯讀角色已遮蔽內容）"
			}
		}
		if kind == "alerts" {
			delete(item, "metadata")
			delete(item, "dedup_key")
			if text := textOf(item["title"]); text != "" {
				item["title"] = "（唯讀角色已遮蔽內容）"
			}
		}
	}
	return result
}

// PublicServices trims service records to the fields non-admins may see.
func PublicServices(result map[string]any, actor string) map[string]any {
	if Role(actor) == "admin" {
		return result
	}
	visible := setOf([]string{
		"id", "name", "kind", "model", "enabled", "is_default", "source", "effective", "read_only",
	})
	var items []any
	switch value := result["items"].(type) {
	case []any:
		items = value
	case []map[string]any:
		items = make([]any, 0, len(value))
		for _, entry := range value {
			items = append(items, entry)
		}
	}
	trimmed := make([]any, 0, len(items))
	for _, entry := range items {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		kept := make(map[string]any, len(item))
		for key, value := range item {
			if visible[key] {
				kept[key] = value
			}
		}
		trimmed = append(trimmed, kept)
	}
	copied := make(map[string]any, len(result))
	for key, value := range result {
		copied[key] = value
	}
	copied["items"] = trimmed
	return copied
}

func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}
