package jobs

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// defaultLeaseOwner builds "host:pid:token12", the same shape Python writes so a
// mixed-version deployment can still probe each other's leases.
func defaultLeaseOwner() string {
	host, _ := os.Hostname()
	token := make([]byte, 6)
	if _, err := rand.Read(token); err != nil {
		return fmt.Sprintf("%s:%d:000000000000", host, os.Getpid())
	}
	return fmt.Sprintf("%s:%d:%s", host, os.Getpid(), hex.EncodeToString(token))
}

// LeaseOwnerAlive reports whether the recorded worker may still be running.
//
// A lease owner looks like "host:pid:token". On this host the process is probed
// directly, which lets a restarted server reclaim its own orphaned jobs without
// waiting for the lease to expire. A lease from another host counts as alive
// because it may still be working.
func LeaseOwnerAlive(leaseOwner string) bool {
	parts := strings.Split(leaseOwner, ":")
	if len(parts) < 2 {
		return false
	}
	pid, err := parsePID(parts[1])
	if err != nil || pid <= 0 {
		return false
	}
	host, _ := os.Hostname()
	if parts[0] != host {
		return true
	}
	return processAlive(pid)
}

func parsePID(value string) (int, error) {
	pid := 0
	if value == "" {
		return 0, fmt.Errorf("empty pid")
	}
	for index := 0; index < len(value); index++ {
		char := value[index]
		if char < '0' || char > '9' {
			return 0, fmt.Errorf("invalid pid %q", value)
		}
		pid = pid*10 + int(char-'0')
	}
	return pid, nil
}
