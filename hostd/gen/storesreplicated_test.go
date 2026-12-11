package gen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// TestStoresReplicatedBinding (ADR-060): the platform gets
// TW_STORES_REPLICATED only when the instance's DO storage is replicated
// (a cluster section) and the app has stores to hand over.
func TestStoresReplicatedBinding(t *testing.T) {
	const line = `(name = "TW_STORES_REPLICATED", text = "1")`
	for _, tc := range []struct {
		name    string
		stores  bool
		cluster bool
		want    bool
	}{
		{"stores, replicated", true, true, true},
		{"stores, local", true, false, false},
		{"no stores, replicated", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &bundle.App{Name: "w", Main: "index.js", CompatDate: "2026-04-01",
				Modules: map[string][]byte{"index.js": []byte("export default { fetch() { return new Response('ok'); } };")},
				Classes: map[string]*bundle.Class{}}
			if tc.stores {
				app.Stores = []bundle.StoreBinding{{Kind: "kv", Binding: "CACHE", Name: "cache"}, {Kind: "d1", Binding: "DB", Name: "db"}}
			}
			dir := filepath.Join(t.TempDir(), "i")
			o := Options{Dir: dir, DOStorage: filepath.Join(dir, "do"), DeploymentID: "dp_1", Workload: "w"}
			if tc.cluster {
				o.Cluster = testCluster
			}
			if _, err := Generate(app, o); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(filepath.Join(dir, "config.capnp"))
			if got := strings.Count(string(b), line); got != map[bool]int{true: 1, false: 0}[tc.want] {
				t.Fatalf("%s appears %d times", line, got)
			}
		})
	}
}
