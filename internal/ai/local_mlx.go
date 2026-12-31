package ai

import (
	"context"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// localMLXTimeoutSeconds covers the clips that wait their turn on one Mac: three
	// models take about half a minute for four minutes of speech, one clip at a time.
	localMLXTimeoutSeconds = 900.0
	// localMLXDialTimeout tells a Mac that sleeps from one that is busy.
	localMLXDialTimeout = 10 * time.Second
	// localMLXRest is how long a Mac that failed is only asked when no other is left.
	localMLXRest = time.Minute
	// LocalMLXMoreEnv lists the addresses of further Macs with the same model and key.
	LocalMLXMoreEnv = "VIDORA_TRANSCRIPTION_MORE_MACS"
)

// LocalMLXPeers reads the further Macs a deployment may transcribe on.
func LocalMLXPeers(env map[string]string) []string {
	return strings.FieldsFunc(env[LocalMLXMoreEnv], func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
}

// macs remembers what this process has running where.
var macs = struct {
	sync.Mutex
	running map[string]int
	resting map[string]time.Time
}{running: map[string]int{}, resting: map[string]time.Time{}}

// takeMac reserves the least busy Mac that was not tried yet, the first named among equals.
func takeMac(bases []string, tried map[string]bool) string {
	macs.Lock()
	defer macs.Unlock()
	best, now := "", time.Now()
	rests := func(base string) bool { return now.Before(macs.resting[base]) }
	for _, base := range bases {
		if tried[base] {
			continue
		}
		if best == "" || rests(best) && !rests(base) ||
			rests(best) == rests(base) && macs.running[base] < macs.running[best] {
			best = base
		}
	}
	if best != "" {
		macs.running[best]++
	}
	return best
}

func releaseMac(base string, failed bool) {
	macs.Lock()
	defer macs.Unlock()
	if macs.running[base]--; macs.running[base] <= 0 {
		delete(macs.running, base)
	}
	delete(macs.resting, base)
	if failed {
		macs.resting[base] = time.Now().Add(localMLXRest)
	}
}

// localMLXTranscribe sends a clip to one of the user's own Macs, and to the next one when
// the first cannot answer. Every address is checked before any of them gets the recording.
func localMLXTranscribe(ctx context.Context, client Doer, provider Provider, audioPath, language string) (map[string]any, error) {
	bases, tried := []string{}, map[string]bool{}
	for _, base := range append([]string{provider.BaseURL}, provider.Peers...) {
		base = strings.TrimRight(base, "/")
		if !LocalMLXEndpoint(base) {
			return nil, runtimeErrorf("MLX 轉錄只能使用本機、內網或 Tailscale 位址。")
		}
		bases = append(bases, base)
	}
	// Do not follow a redirect or route private audio via HTTP_PROXY.
	if c, ok := client.(*http.Client); ok {
		private := *c
		private.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		private.Transport = &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: localMLXDialTimeout}).DialContext}
		client = &private
	}
	var failure error
	for base := takeMac(bases, tried); base != ""; base = takeMac(bases, tried) {
		tried[base] = true
		attempt := provider
		if len(tried) < len(bases) {
			attempt.Retry = &RetryPolicy{} // another Mac is quicker than waiting for this one
		}
		reply, err := openAITranscribe(ctx, client, attempt, base, audioPath, language)
		releaseMac(base, err != nil && ctx.Err() == nil)
		if err == nil || ctx.Err() != nil {
			return reply, err
		}
		failure = err
	}
	return nil, failure
}

// usedModels tells whether the Mac worked with the models the service names. An older
// worker ignores the choice.
func usedModels(reply map[string]any, provider Provider) bool {
	want := []string{provider.Model}
	if provider.Voters != VotersOff {
		want = append(want, strings.Split(provider.Voters, ",")...)
	}
	used, _ := reply["models"].([]any)
	return slices.EqualFunc(used, want, func(name any, want string) bool { return name == want })
}
