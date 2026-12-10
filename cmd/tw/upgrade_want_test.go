package main

import (
	"strings"
	"testing"
)

func TestUpgradeWantVersionKeepsPrerelease(t *testing.T) {
	for in, want := range map[string]string{
		"0.6.0":              "0.6.0",
		"v0.6.0":             "0.6.0",
		"0.6.0-rc.1":         "0.6.0-rc.1",
		"v0.5.0-rc.a8d0f87e": "0.5.0-rc.a8d0f87e",
	} {
		got, err := upgradeWantVersion([]string{in}, "tw upgrade")
		if err != nil || got != want {
			t.Errorf("upgradeWantVersion(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got, err := upgradeWantVersion(nil, "tw upgrade"); err != nil || got != "" {
		t.Errorf("no argument: %q, %v; want empty", got, err)
	}
	if _, err := upgradeWantVersion([]string{"0.6"}, "tw upgrade"); err == nil {
		t.Error("0.6: want an error")
	}
	// The npm plan names the version as asked (the release rehearsal's
	// tarball check depends on it).
	if got, want := (installInfo{Channel: channelNPM}).upgradeCommand("0.6.0-rc.1"), "tailworks@0.6.0-rc.1"; !strings.Contains(got, want) {
		t.Errorf("npm upgrade command %q does not name %s", got, want)
	}
}
