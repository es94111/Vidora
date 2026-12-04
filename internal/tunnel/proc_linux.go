package tunnel

import (
	"os/exec"
	"syscall"
)

// setPdeathsig ties the child's life to Vidora's on Linux: when the
// Vidora process dies — for any reason, including SIGKILL — the kernel
// delivers SIGTERM to cloudflared, so a dead Vidora never leaves a
// zombie replica registered on the tunnel.
func setPdeathsig(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
