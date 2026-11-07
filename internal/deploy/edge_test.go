package deploy

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// socketDir returns a short-lived directory for Unix sockets. macOS refuses
// binds beyond ~104 characters, and t.TempDir embeds long test names, so
// sockets live under a short mktemp base instead.
func socketDir(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("/tmp", "vid")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	return directory
}

// serveEdge speaks just enough of the HAProxy runtime protocol over a Unix
// socket to pin the wire format the switch depends on.
func serveEdge(t *testing.T, replies map[string]string, record *[]string) string {
	t.Helper()
	path := filepath.Join(socketDir(t), "edge.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			scanner := bufio.NewScanner(connection)
			if scanner.Scan() {
				line := scanner.Text()
				*record = append(*record, line)
				for prefix, reply := range replies {
					if strings.HasPrefix(line, prefix) {
						connection.Write([]byte(reply))
						break
					}
				}
			}
			connection.Close()
		}
	}()
	return path
}

// TestEdgeSocketWireFormat pins the runtime commands the controller sends and
// the reply parsing the routing decisions read.
func TestEdgeSocketWireFormat(t *testing.T) {
	record := []string{}
	path := serveEdge(t, map[string]string{
		"get weight be_vidora/blue":  "100 (initial 1)\n",
		"get weight be_vidora/green": "0 (initial 1)\n",
		"set server ":                "",
	}, &record)
	edge := NewEdgeSocket(path, "be_vidora")

	weight, err := edge.Weight("blue")
	if err != nil || weight != 100 {
		t.Fatalf("blue weight = %d, %v", weight, err)
	}
	if weight, err = edge.Weight("green"); err != nil || weight != 0 {
		t.Fatalf("green weight = %d, %v", weight, err)
	}
	if err := edge.SetWeight("green", 0); err != nil {
		t.Fatalf("set weight: %v", err)
	}
	want := []string{
		"get weight be_vidora/blue",
		"get weight be_vidora/green",
		"set server be_vidora/green weight 0",
	}
	for index, line := range want {
		if record[index] != line {
			t.Fatalf("command %d = %q, want %q", index, record[index], line)
		}
	}
}

// TestEdgeSocketFailuresSurface keeps socket failures loud instead of
// silently routing on stale state.
func TestEdgeSocketFailuresSurface(t *testing.T) {
	edge := NewEdgeSocket(filepath.Join(t.TempDir(), "missing.sock"), "be_vidora")
	if _, err := edge.Weight("blue"); err == nil {
		t.Fatal("missing socket must fail")
	}
	record := []string{}
	path := serveEdge(t, map[string]string{"get weight ": "garbage\n"}, &record)
	if _, err := NewEdgeSocket(path, "be_vidora").Weight("blue"); err == nil {
		t.Fatal("garbage reply must fail")
	}
}
