package deploy

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Edge is the HAProxy runtime surface the switch depends on (plan §3.5): read
// the effective weights and move traffic between colours without reloading.
type Edge interface {
	// Weight returns a server's current weight.
	Weight(server string) (int, error)
	// SetWeight changes a server's weight (0 = receives no new connections).
	SetWeight(server string, weight int) error
	// Connections returns the server's current session count (scur), which is
	// what drain waits on before a colour may stop.
	Connections(server string) (int, error)
}

// EdgeError marks a runtime-socket failure.
type EdgeError struct{ Detail string }

func (e *EdgeError) Error() string { return "HAProxy runtime 操作失敗：" + e.Detail }

// EdgeSocket speaks the HAProxy admin Unix-socket protocol. The socket file
// lives on the shared volume both the edge and this controller mount
// (compose.bluegreen.yaml), so no tooling is needed inside the edge image.
type EdgeSocket struct {
	path    string
	backend string
}

// NewEdgeSocket builds a runtime client for one backend ("be_vidora").
func NewEdgeSocket(socketPath, backend string) *EdgeSocket {
	return &EdgeSocket{path: socketPath, backend: backend}
}

// command sends one runtime command and collects the reply. The socket closes
// after each command, so read-until-EOF is the response boundary.
func (e *EdgeSocket) command(ctx context.Context, line string) (string, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", e.path)
	if err != nil {
		return "", &EdgeError{Detail: err.Error()}
	}
	defer connection.Close()
	if deadline, ok := ctx.Deadline(); ok {
		connection.SetDeadline(deadline)
	} else {
		connection.SetDeadline(time.Now().Add(5 * time.Second))
	}
	if _, err := connection.Write([]byte(line + "\n")); err != nil {
		return "", &EdgeError{Detail: err.Error()}
	}
	var reply strings.Builder
	scanner := bufio.NewScanner(connection)
	for scanner.Scan() {
		reply.WriteString(scanner.Text())
		reply.WriteString("\n")
	}
	return reply.String(), nil
}

func (e *EdgeSocket) serverRef(server string) string {
	return e.backend + "/" + server
}

// Weight reads one server's effective weight ("100 (initial 1)").
func (e *EdgeSocket) Weight(server string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := e.command(ctx, "get weight "+e.serverRef(server))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(strings.TrimSpace(reply))
	if len(fields) == 0 {
		return 0, &EdgeError{Detail: "empty weight reply"}
	}
	weight, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, &EdgeError{Detail: "unreadable weight reply"}
	}
	return weight, nil
}

// SetWeight moves a server's weight, which changes future connection routing
// without touching established connections.
func (e *EdgeSocket) SetWeight(server string, weight int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := e.command(ctx, fmt.Sprintf("set server %s weight %d", e.serverRef(server), weight))
	return err
}

// Connections reads one server's current session count (scur) from the stats
// table — the number drain watches reach zero.
func (e *EdgeSocket) Connections(server string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := e.command(ctx, "show stat")
	if err != nil {
		return 0, err
	}
	lines := strings.Split(reply, "\n")
	scurColumn := -1
	for _, line := range lines {
		if !strings.HasPrefix(line, "# ") {
			continue
		}
		for index, field := range strings.Split(strings.TrimPrefix(line, "# "), ",") {
			if field == "scur" {
				scurColumn = index
			}
		}
		break
	}
	for _, line := range lines {
		fields := strings.Split(line, ",")
		if len(fields) < 2 || fields[0] != e.backend || fields[1] != server {
			continue
		}
		if scurColumn < 0 || scurColumn >= len(fields) {
			return 0, &EdgeError{Detail: "unreadable stats row"}
		}
		connections, err := strconv.Atoi(fields[scurColumn])
		if err != nil {
			return 0, &EdgeError{Detail: "unreadable session count"}
		}
		return connections, nil
	}
	return 0, &EdgeError{Detail: "server missing from stats"}
}
