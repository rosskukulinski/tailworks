package main

import (
	"os"
	"path/filepath"
	"testing"
)

// #827: a wrong-version release whose mgmt then stalls is reported by its
// version, with the stall after it.
func TestUpgradeHealthWhy(t *testing.T) {
	t.Parallel()
	var w upgradeHealthWhy
	if got := w.String(); got != "not answering" {
		t.Fatalf("no check: %q", got)
	}
	w.noAnswer("mgmt: connection refused")
	if got := w.String(); got != "mgmt: connection refused" {
		t.Fatalf("no answer yet: %q", got)
	}
	w.answer("mgmt replica rp_1 runs 0.0.1")
	if got := w.String(); got != "mgmt replica rp_1 runs 0.0.1" {
		t.Fatalf("answered: %q", got)
	}
	w.noAnswer("mgmt: context deadline exceeded")
	if got, want := w.String(), "mgmt replica rp_1 runs 0.0.1; then mgmt: context deadline exceeded"; got != want {
		t.Fatalf("answered, then a stall: %q, want %q", got, want)
	}
	w.answer("workload app is failed boom")
	if got := w.String(); got != "workload app is failed boom" {
		t.Fatalf("a later answer: %q", got)
	}
}

func TestUpgradeFlush(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := upgradeFlush(d, "", filepath.Join(d, "missing")); err != nil {
		t.Fatalf("upgradeFlush: %v", err)
	}
}
