package account

import (
	"crypto/rand"
	"encoding/hex"
)

// NewAuditID returns a random RFC 4122 version 4 identifier formatted the way
// Python's str(uuid.uuid4()) is, so audit ids look the same in both stacks.
func NewAuditID() string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(raw)
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" +
		encoded[16:20] + "-" + encoded[20:32]
}
