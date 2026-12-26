package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The page's nginx refuses a body larger than 1 MB unless told otherwise, and
// answers with an HTML page: every upload the API takes must pass it.
func TestTheWebProxyLetsUploadsThrough(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "services", "web-ui", "nginx.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		location string
		mb       int
	}{
		// An OT sensor's batch, 64 MB (handlers.MaxIngestBytes), is the largest
		// but for the logs and the archives, below.
		{"location /api/ {", 65},
		// Zeek logs, 512 MB (handlers.MaxZeekBytes); a retention archive, 1 GB.
		{"location ~ ^/api/(ot-assets/import/zeek|compliance/retention/archives/verify)$ {", 1025},
	} {
		_, block, found := strings.Cut(string(body), c.location)
		if !found {
			t.Errorf("no %s", c.location)
			continue
		}
		block, _, _ = strings.Cut(block, "}")
		m := regexp.MustCompile(`client_max_body_size\s+(\d+)m;`).FindStringSubmatch(block)
		if m == nil {
			t.Errorf("%s keeps nginx's limit of 1 MB", c.location)
			continue
		}
		if mb, _ := strconv.Atoi(m[1]); mb < c.mb {
			t.Errorf("%s: %d MB refuses uploads the API takes", c.location, mb)
		}
	}
}
