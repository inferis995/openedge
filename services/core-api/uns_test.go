package main

import "testing"

// What asks for a namespace pass, and tells the historian that the tags
// changed: every way to change them, and none that only looks.
func TestWhatChangesTheNamespace(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/tags":                         true,
		"/api/tags/5":                       true,
		"/api/tags/sheet/apply":             true,
		"/api/tags/sheet/preview":           false,
		"/api/tags/5/write":                 false,
		"/api/tagsets":                      false,
		"/api/history/storage":              true,
		"/api/engineering/apply":            true,
		"/api/engineering/ede/apply":        true,
		"/api/engineering/bacnet/apply":     true,
		"/api/engineering/haystack/apply":   true,
		"/api/engineering/rename/apply":     true,
		"/api/engineering/delete/apply":     true,
		"/api/engineering/preview":          false,
		"/api/engineering/ede/preview":      false,
		"/api/engineering/haystack/preview": false,
		"/api/engineering/delete/preview":   false,
	} {
		if got := unsRelevant(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}
