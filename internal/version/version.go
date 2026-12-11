// Package version is the release every OpenEdge binary was built from.
//
// The release workflow (.github/workflows/build.yml), the Makefile and every
// Dockerfile set these with the linker:
//
//	go build -ldflags "-X github.com/ralph/industrial-edge-middleware/internal/version.Version=3.21.0 \
//	                   -X github.com/ralph/industrial-edge-middleware/internal/version.Commit=abc1234"
//
// A binary built without them (go run, go test, an IDE) still answers: with
// OPENEDGE_VERSION if the environment carries one (core-api images before
// this package set only that), otherwise with the VCS revision Go embedded,
// otherwise "dev". docs/development/RELEASES.md describes the version scheme.
package version

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
)

// Set at link time. Empty means "not set by the build".
var (
	// Version is the SemVer of the release, without the leading "v".
	Version = ""
	// Commit is the git revision the binary was built from.
	Commit = ""
	// Date is the build time, RFC 3339, UTC.
	Date = ""
)

// Info is what /api/system/version and `openedge version` report.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	Date      string `json:"build_date,omitempty"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
	// Release is false for a build that did not come from a release tag:
	// a developer build, or a master image published by CI.
	Release bool `json:"release"`
}

// Get returns the version of the running binary.
func Get() Info {
	info := Info{
		Version:   strings.TrimPrefix(strings.TrimSpace(Version), "v"),
		Commit:    strings.TrimSpace(Commit),
		Date:      strings.TrimSpace(Date),
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	if info.Version == "" {
		if v := strings.TrimPrefix(strings.TrimSpace(os.Getenv("OPENEDGE_VERSION")), "v"); v != "" && v != "latest" {
			info.Version = v
		}
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if info.Commit == "" {
					info.Commit = s.Value
				}
			case "vcs.time":
				if info.Date == "" {
					info.Date = s.Value
				}
			}
		}
	}
	if len(info.Commit) > 12 {
		info.Commit = info.Commit[:12]
	}
	if info.Version == "" {
		info.Version = "dev"
	}
	info.Release = IsRelease(info.Version)
	return info
}

// String is the one-line form: "3.21.0 (abc1234def01)".
func String() string {
	i := Get()
	if i.Commit == "" {
		return i.Version
	}
	return i.Version + " (" + i.Commit + ")"
}

var (
	semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)
	// `git describe` for a commit after a tag: 3.20.1-315-ga938095.
	describeSuffix = regexp.MustCompile(`-[0-9]+-g[0-9a-f]+(-dirty)?$`)
)

// IsRelease reports whether v is a SemVer release, X.Y.Z with an optional
// pre-release suffix (3.21.0-rc.1), as produced from a vX.Y.Z tag. A
// `git describe` string for an untagged commit is not a release.
func IsRelease(v string) bool {
	v = strings.TrimPrefix(v, "v")
	return semver.MatchString(v) && !describeSuffix.MatchString(v) && !strings.HasSuffix(v, "-dirty")
}

// LogStartup writes the version once, so a log excerpt sent with a support
// request says which release produced it.
func LogStartup() {
	log.Printf("[openedge] %s version %s", filepath.Base(os.Args[0]), String())
}
