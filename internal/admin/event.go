package admin

import "strings"

// EventCode is the short identifier a user can quote to an administrator for
// one recorded usage or error row. It is derived from the row id (the first
// eight hex digits of the UUID), so the same code finds the row in both the
// usage log and the service-error log when a failure wrote both. It carries
// no content from the request itself.
func EventCode(id string) string {
	digits := strings.ReplaceAll(id, "-", "")
	if len(digits) > 8 {
		digits = digits[:8]
	}
	if digits == "" {
		return ""
	}
	return "EVT-" + strings.ToUpper(digits)
}

// ParseEventPrefix normalises an administrator's event filter — the code as
// displayed ("EVT-1A2B3C4D"), a bare prefix, or a full row id — into the id
// prefix a LIKE match can use. The first eight characters of a UUID contain
// no dash, so a prefix of four to eight hex digits matches positionally.
// Anything else is rejected rather than silently matching nothing.
func ParseEventPrefix(value string) (string, bool) {
	text := strings.TrimSpace(value)
	if len(text) >= 4 && strings.EqualFold(text[:4], "EVT-") {
		text = text[4:]
	}
	text = strings.ReplaceAll(text, "-", "")
	if len(text) > 8 {
		text = text[:8]
	}
	if len(text) < 4 {
		return "", false
	}
	for _, character := range text {
		isDigit := character >= '0' && character <= '9'
		isHex := (character >= 'a' && character <= 'f') || (character >= 'A' && character <= 'F')
		if !isDigit && !isHex {
			return "", false
		}
	}
	return strings.ToLower(text), true
}
