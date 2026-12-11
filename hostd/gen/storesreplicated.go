package gen

import "github.com/rosskukulinski/tailworks/hostd/bundle"

// storesReplicatedBinding tells the platform's Store objects that this
// instance's DO storage is replicated to a bucket (Options.Cluster,
// cluster.go), so its KV and D1 stores hand over from mgmt's journal to
// replicated DO storage (ADR-060, hostd/gen/js/store.js). Without it every
// store keeps journaling.
func storesReplicatedBinding(app *bundle.App, o Options) string {
	if o.Cluster == nil || len(app.Stores) == 0 {
		return ""
	}
	return "    (name = \"TW_STORES_REPLICATED\", text = \"1\"),\n"
}
