package tunnel

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// startCloudflared launches `cloudflared tunnel run` with the token in
// the TUNNEL_TOKEN environment variable and returns its handle. The
// child's stdout/stderr are forwarded line by line to logf (wired to
// Vidora's redacting logger in main.go); cloudflared never prints the
// token, and Vidora never logs the command line or the environment.
//
// Argument order matters: --no-autoupdate is a tunnel-level flag and
// must precede the run subcommand (`cloudflared tunnel --no-autoupdate
// run`); after `run` cloudflared rejects it and the child exits at once.
func startCloudflared(binaryPath, token string, logf func(format string, args ...any)) (*childHandle, error) {
	cmd := exec.Command(binaryPath, "tunnel", "--no-autoupdate", "run")
	cmd.Env = append(os.Environ(), "TUNNEL_TOKEN="+token)
	setPdeathsig(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	forward := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			if logf != nil {
				logf("cloudflared: %s", scanner.Text())
			}
		}
	}
	go forward(stdout)
	go forward(stderr)

	handle := &childHandle{done: make(chan struct{})}
	go func() {
		handle.err = cmd.Wait()
		close(handle.done)
	}()
	handle.stop = func() {
		if cmd.Process == nil {
			return
		}
		// Ask first: cloudflared deregisters its connections on SIGTERM,
		// which is exactly the clean replica removal failover wants.
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-handle.done:
		case <-time.After(childStopGrace):
			_ = cmd.Process.Kill()
			<-handle.done
		}
	}
	return handle, nil
}
