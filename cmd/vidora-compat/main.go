package main

// Command vidora-compat prints the deployment compatibility manifest as JSON.
// The image build writes its output to /usr/local/share/vidora/compat.json so a
// deploy controller can judge an image before booting it; the running server
// serves the same manifest at /api/compat.

import (
	"fmt"
	"os"
	"strings"

	"github.com/es94111/vidora/internal/compat"
)

func main() {
	manifest := compat.Current(strings.TrimSpace(os.Getenv("VIDORA_VERSION")))
	encoded, err := manifest.Marshal()
	if err != nil {
		fmt.Fprintln(os.Stderr, "vidora-compat: 無法產生相容性 manifest")
		os.Exit(1)
	}
	fmt.Println(string(encoded))
}
