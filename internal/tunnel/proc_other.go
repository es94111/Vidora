//go:build !linux

package tunnel

import "os/exec"

// setPdeathsig is a no-op off Linux: Pdeathsig is a Linux-only
// mechanism. Other platforms rely on Supervisor.Stop during graceful
// shutdown (the production image is Linux, where the tie exists).
func setPdeathsig(cmd *exec.Cmd) {}
