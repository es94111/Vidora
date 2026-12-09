// Package version holds the release identifier shared by the server binaries.
//
// The value mirrors the root VERSION file, which release.yml and
// docker-publish.yml read; TestMatchesVersionFile keeps the two in sync.
package version

// Version is the development fallback; CI overrides it through VIDORA_VERSION
// and the VERSION file is the source of truth for tags and images.
const Version = "1.120.0"

// Commit is replaced at build time through -ldflags for local builds that do
// not set VIDORA_BUILD_COMMIT.
var Commit = ""
