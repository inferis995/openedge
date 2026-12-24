package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Third-party images run at one exact version, the same everywhere.
//
// They were on floating tags (eclipse-mosquitto:2, timescaledb:latest-pg16). Docker
// never downloads a tag it already has, so a server kept the broker of the day it was
// installed, a vulnerable one included, and nobody could say which version a plant ran.
func TestThirdPartyImagesArePinnedOnce(t *testing.T) {
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "docker-compose*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no compose files in %s (%v)", root, err)
	}
	files = append(files, filepath.Join(root, "internal", "handlers", "edgebox", "docker-compose.yml"))

	// image: name:tag, or image: ${VARIABLE:-name:tag}
	line := regexp.MustCompile(`(?m)^\s+image:\s+(?:\$\{[A-Z_]+:-)?([^\s}]+):([^\s:}]+)\}?\s*$`)
	exact := regexp.MustCompile(`^v?\d+\.\d+(\.\d+)?([-.][0-9A-Za-z.]+)*$`)
	seen := map[string]string{}
	where := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range line.FindAllStringSubmatch(string(b), -1) {
			name, tag := m[1], m[2]
			if strings.HasPrefix(name, "openedge-") || strings.HasPrefix(name, "industrial-driver-") {
				continue // built here
			}
			if !exact.MatchString(tag) {
				t.Errorf("%s: %s:%s is not one exact version", filepath.Base(f), name, tag)
			}
			if other, ok := seen[name]; ok && other != tag {
				t.Errorf("%s runs %s:%s and %s runs %s:%s", filepath.Base(f), name, tag, where[name], name, other)
			}
			seen[name], where[name] = tag, filepath.Base(f)
		}
	}
	for _, name := range []string{"timescale/timescaledb", "eclipse-mosquitto", "redis", "caddy", "traefik"} {
		if seen[name] == "" {
			t.Errorf("%s was not found in any compose file: this test no longer reads them correctly", name)
		}
	}
	if strings.HasPrefix(seen["eclipse-mosquitto"], "2.1.0") || strings.HasPrefix(seen["eclipse-mosquitto"], "2.1.1") ||
		strings.HasPrefix(seen["eclipse-mosquitto"], "2.1.2") {
		t.Errorf("eclipse-mosquitto:%s has a remote code execution before login (CVE-2026-110486)", seen["eclipse-mosquitto"])
	}
}

// A released version is one version: every service of the overlay follows
// OPENEDGE_IMAGE_TAG, which has no default, and the release publishes each of them.
func TestReleasedImagesOverlay(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "docker-compose.ghcr.yml"))
	if err != nil {
		t.Fatal(err)
	}
	build, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "build.yml"))
	if err != nil {
		t.Fatal(err)
	}
	overlay := string(b)
	if strings.Contains(overlay, "OPENEDGE_IMAGE_TAG:-") {
		t.Error("OPENEDGE_IMAGE_TAG has a default: a server would run a version nobody chose")
	}
	services := regexp.MustCompile(`(?m)^    image: \$\{OPENEDGE_IMAGE_REGISTRY:-ghcr\.io/inferis995/openedge-\}([a-z-]+):\$\{OPENEDGE_IMAGE_TAG`).FindAllStringSubmatch(overlay, -1)
	if len(services) < 7 {
		t.Fatalf("found %d released services in the overlay, expected at least 7", len(services))
	}
	for _, s := range services {
		if !strings.Contains(string(build), "- service: "+s[1]+"\n") {
			t.Errorf("the overlay pulls %s, which build.yml does not publish", s[1])
		}
	}
}
