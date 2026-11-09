package share

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Guest-link token and password primitives, copied from vidora/sharing.py.
const (
	// ViewCookie carries a plain viewer session for one share link.
	ViewCookie = "vidora_share_view"
	// GoogleCookie carries a signed Google identity for allowlisted shares.
	GoogleCookie = "vidora_share_google"
	// ViewTTL is how long one viewing grant lasts, before the link's own expiry.
	ViewTTL = 8 * 60 * 60
	// HistoryDays is how much viewing history the owner can still read.
	HistoryDays = 30
	// PasswordIterations is the PBKDF2 cost stored inside password_hash.
	PasswordIterations = 600_000
	// TokenPattern matches a rendered guest token (32 random bytes, base64url).
	TokenPattern = `[A-Za-z0-9_-]{43}`
)

var tokenPattern = regexp.MustCompile(`^` + TokenPattern + `$`)

// HashValue is sha256 hex, used for session hashes and rate-limit keys.
func HashValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// macValue is a domain-separated HMAC over value with the session secret. It is
// exported so the HTTP layer can reuse the same primitive for its own cookies.
func macValue(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// Token renders the share id as a redisplayable URL segment.
//
// A domain-separated 128-bit MAC lets the owner see the link again without
// storing a bearer credential, and it keeps the existing URL format.
func Token(secret, shareID string) string {
	raw, err := hex.DecodeString(strings.ReplaceAll(shareID, "-", ""))
	if err != nil || len(raw) != 16 {
		return ""
	}
	signature, err := hex.DecodeString(macValue(secret, "share-link:v1:"+shareID))
	if err != nil || len(signature) < 16 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(append(raw, signature[:16]...))
}

// ValidToken reports whether value has the shape of a guest token. The check
// happens before any database lookup, exactly like Python's re.fullmatch.
func ValidToken(value string) bool { return tokenPattern.MatchString(value) }

// tokenShareID recovers the share id from a legacy random link or its
// redisplayable alias. Both resolve to the same row, never a new allowance.
func tokenShareID(secret, token string) (string, bool) {
	if !ValidToken(token) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(Token(secret, formatUUID(raw[:16]))), []byte(token)) != 1 {
		return "", false
	}
	return formatUUID(raw[:16]), true
}

// formatUUID renders 16 bytes as the canonical 8-4-4-4-12 form Python's
// str(uuid.UUID(bytes=...)) produces.
func formatUUID(raw []byte) string {
	encoded := hex.EncodeToString(raw)
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" +
		encoded[16:20] + "-" + encoded[20:32]
}

// NewPasswordHash salts and stretches a share password. The salt is random, so
// only the verification path is reproducible in a fixture.
func NewPasswordHash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return passwordHash(password, hex.EncodeToString(salt)), nil
}

// passwordHash formats pbkdf2_sha256 the way vidora/sharing.py stores it.
func passwordHash(password, salt string) string {
	raw, err := hex.DecodeString(salt)
	if err != nil {
		return ""
	}
	digest, err := pbkdf2.Key(sha256.New, password, raw, PasswordIterations, sha256.Size)
	if err != nil {
		return ""
	}
	return "pbkdf2_sha256$" + strconv.Itoa(PasswordIterations) + "$" + salt + "$" + hex.EncodeToString(digest)
}

// PasswordMatches verifies a typed password against a stored hash. An empty
// hash means "this link is not password protected", which always matches.
func PasswordMatches(password, encoded string) bool {
	if encoded == "" {
		return true
	}
	if len(password) > 128 {
		return false
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 100_000 || iterations > 2_000_000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	digest, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest)), []byte(strings.ToLower(parts[3]))) == 1
}

// text validates and trims a user-supplied string, mirroring share._text.
func text(value any, label string, maximum int) (string, error) {
	typed, ok := value.(string)
	if !ok || len([]rune(typed)) > maximum || hasControl(typed) {
		return "", errorf(StatusBadRequest, "%s格式不正確，最多 %d 個字元。", label, maximum)
	}
	return strings.TrimSpace(typed), nil
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 32 {
			return true
		}
	}
	return false
}

var emailPattern = regexp.MustCompile(
	`^[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?\.[A-Za-z]{2,63}$`)

// Email validates a recipient address, mirroring share._email.
func Email(value any) (string, error) {
	vetted, err := text(value, "電子郵件", 254)
	if err != nil {
		return "", err
	}
	vetted = strings.ToLower(vetted)
	if !emailPattern.MatchString(vetted) {
		return "", newError(StatusBadRequest, "電子郵件格式不正確。")
	}
	return vetted, nil
}

// MaskedEmail hides everything but the first character of the local part, so an
// owner can recognise a viewer without the log exposing the address.
func MaskedEmail(value string) string {
	if value == "" {
		return ""
	}
	at := strings.IndexByte(value, '@')
	if at < 0 {
		return ""
	}
	if at == 0 {
		return "***" + value
	}
	return value[:1] + "***" + value[at:]
}

// secret is the deployment secret that signs share links and viewer cookies.
// VIDORA_SHARE_LINK_SECRET (審查 C3-4) scopes these signatures separately from
// the session cookies VIDORA_SESSION_SECRET signs: one leaked share-link secret
// then no longer forges admin sessions. Deployments that never split the two
// keep one value for both, so existing links and cookies stay valid.
func secret() string {
	if value := strings.TrimSpace(os.Getenv("VIDORA_SHARE_LINK_SECRET")); value != "" {
		return value
	}
	return strings.TrimSpace(os.Getenv("VIDORA_SESSION_SECRET"))
}

// NewUUID returns a random RFC 4122 version 4 identifier, formatted like
// Python's str(uuid.uuid4()).
func NewUUID() string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return formatUUID(raw)
}

// TokenShareID is the exported form of tokenShareID, for callers that need to
// resolve a legacy link without touching the database first.
func TokenShareID(token string) (string, bool) { return tokenShareID(secret(), token) }
