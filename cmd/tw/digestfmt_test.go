package main

import (
	"strings"
	"testing"
)

// TestShortDigest (issue #984): digests of every length print, none
// panics, and a full sha256 digest prints as it did before the helper.
func TestShortDigest(t *testing.T) {
	t.Parallel()
	full := "sha256:" + strings.Repeat("0123456789abcdef", 4) // 71 characters
	if len(full) != 71 {
		t.Fatalf("fixture: len %d, want 71", len(full))
	}
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"18: shorter than the cut", "sha256:0123456789a", "sha256:0123456789a"},
		{"19: the cut exactly", "sha256:0123456789ab", "sha256:0123456789ab"},
		{"71: a full sha256 digest", full, "sha256:0123456789ab…"},
		{"a rune is not cut in half", strings.Repeat("é", 20), strings.Repeat("é", 19) + "…"},
	} {
		if got := shortDigest(tc.in); got != tc.want {
			t.Errorf("%s: shortDigest(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
	// What the column printed before the helper, for a full digest.
	if got, old := tsafe(shortDigest(full)), tsafe(full[:19]+"…"); got != old {
		t.Fatalf("full digest column = %q, want the old %q", got, old)
	}
}
