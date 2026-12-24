package batch

import "testing"

func TestShortHash(t *testing.T) {
	for in, want := range map[string]string{"": "", "abcdef012345": "abcdef012345", "0123456789abcdef0": "0123456789abcdef…"} {
		if got := shortHash(in); got != want {
			t.Errorf("shortHash(%q) = %q, want %q", in, got, want)
		}
	}
}
