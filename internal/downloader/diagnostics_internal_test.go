package downloader

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/logging"
)

func TestDialAddressUsesPublicPolicy(t *testing.T) {
	for _, host := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		var checked string
		guard := &Guard{Public: func(address string) bool {
			checked = address
			return IsPublicAddress(address)
		}}
		if err := guard.checkDialAddress(t.Context(), "tcp", net.JoinHostPort(host, "443"), nil); err != nil {
			t.Fatal(err)
		}
		if checked != host {
			t.Fatalf("policy received %q, want %q", checked, host)
		}
	}
}

func TestTransportMessageUsesFixedText(t *testing.T) {
	err := &url.Error{Op: "Get", URL: "https://cdn.example.com/demo", Err: errors.New("source unavailable")}
	if got := transportMessage(err); got != unreachableMessage {
		t.Fatalf("unexpected transport message %q", got)
	}
}

func TestExtractorLogRedactsBeforeTruncation(t *testing.T) {
	var line string
	fetcher := &Fetcher{Logf: func(format string, args ...any) {
		line = fmt.Sprintf(format, args...)
	}}
	stderr := "Authorization: example\nCookie: example\nHTTP 410 https://cdn.example.com/" + strings.Repeat("a", logging.MaxTailRunes)
	fetcher.logFailure("下載", stderr, errors.New("exit status 1"))
	want := "Authorization: [已隱藏]\nCookie: [已隱藏]\nHTTP 410 [已隱藏網址]"
	if !strings.HasSuffix(line, want) {
		t.Errorf("expected masked headers, status and masked URL in diagnostic")
	}
}
