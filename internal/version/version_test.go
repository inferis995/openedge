package version

import "testing"

func TestIsRelease(t *testing.T) {
	for v, want := range map[string]bool{
		"3.21.0":                    true,
		"v3.21.0":                   true,
		"3.21.0-rc.1":               true,
		"0.1.0":                     true,
		"3.20.1-315-ga938095":       false,
		"3.20.1-315-ga938095-dirty": false,
		"3.21.0-dirty":              false,
		"dev":                       false,
		"latest":                    false,
		"3.21":                      false,
		"03.1.0":                    false,
		"":                          false,
	} {
		if got := IsRelease(v); got != want {
			t.Errorf("IsRelease(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestGetPrefersTheLinkerValue(t *testing.T) {
	old := Version
	defer func() { Version = old }()

	Version = "v3.21.0"
	t.Setenv("OPENEDGE_VERSION", "9.9.9")
	if got := Get(); got.Version != "3.21.0" || !got.Release {
		t.Fatalf("Get() = %+v, want the linked 3.21.0 as a release", got)
	}

	Version = ""
	if got := Get().Version; got != "9.9.9" {
		t.Fatalf("without a linked version Get() should fall back to OPENEDGE_VERSION, got %q", got)
	}

	t.Setenv("OPENEDGE_VERSION", "latest")
	if got := Get(); got.Version != "dev" || got.Release {
		t.Fatalf("an unversioned build must say dev, not a release: %+v", got)
	}
}
