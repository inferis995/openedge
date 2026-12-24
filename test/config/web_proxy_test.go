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
	_, api, found := strings.Cut(string(body), "location /api/ {")
	if !found {
		t.Fatal("no location /api/")
	}
	api, _, _ = strings.Cut(api, "}")
	m := regexp.MustCompile(`client_max_body_size\s+(\d+)m;`).FindStringSubmatch(api)
	if m == nil {
		t.Fatal("location /api/ keeps nginx's limit of 1 MB")
	}
	// The largest upload is an OT sensor's batch, 64 MB (handlers.MaxIngestBytes).
	if mb, _ := strconv.Atoi(m[1]); mb < 65 {
		t.Errorf("%d MB refuses uploads the API takes", mb)
	}
}
