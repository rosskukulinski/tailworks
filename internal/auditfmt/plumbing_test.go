package auditfmt

import (
	"slices"
	"testing"
)

func TestPlumbingKinds(t *testing.T) {
	ks := PlumbingKinds()
	if len(ks) != 14 || !slices.IsSorted(ks) {
		t.Fatalf("PlumbingKinds() = %v", ks)
	}
	// Who-did-what kinds are never hidden.
	for _, k := range []string{"deploy", "kill", "create", "mint", "ready", "spawn", "deny", "secret_put", "approval_decision", "tenant_note"} {
		if Plumbing(k) {
			t.Errorf("Plumbing(%q) = true", k)
		}
	}
	if got := HiddenSummary(map[string]int{"secret_release": 2, "credential": 1}); got != "3 plumbing records hidden (credential ×1, secret_release ×2)" {
		t.Errorf("HiddenSummary = %q", got)
	}
	if got := HiddenSummary(nil); got != "" {
		t.Errorf("HiddenSummary(nil) = %q", got)
	}
}
