package mgmt

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// TestBundleCronsNode (#973): a Node-runtime bundle's crons are its
// tailworks.jsonc node.crons schedules, validated as hostd does.
func TestBundleCronsNode(t *testing.T) {
	pack := func(tw string) []byte {
		b, err := bundle.Pack(map[string][]byte{"tailworks.jsonc": []byte(tw), "s.mjs": []byte("1")})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	crons, err := BundleCrons(pack(`{"runtime":"node","main":"s.mjs",
		// comment
		"node":{"crons":[{"path":"/c","schedule":"0 3 * * *"}]}}`))
	if err != nil || !slices.Equal(crons, []string{"0 3 * * *"}) {
		t.Fatalf("crons %q, %v", crons, err)
	}
	if _, err := BundleCrons(pack(`{"runtime":"node","main":"s.mjs","node":{"crons":[{"path":"c","schedule":"0 3 * * *"}]}}`)); err == nil || !strings.Contains(err.Error(), "node.crons[0]") {
		t.Fatalf("bad path accepted: %v", err)
	}
	// node.crons on a workerd bundle is not read (hostd ignores it too).
	if crons, err := BundleCrons(pack(`{"node":{"crons":[{"path":"c","schedule":"x"}]}}`)); err != nil || len(crons) != 0 {
		t.Fatalf("workerd bundle: %q, %v", crons, err)
	}
}
