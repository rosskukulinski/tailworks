package mgmt

import "github.com/rosskukulinski/tailworks/internal/kvwire"

// checkStoreEntries refuses an append (to the journal, or to a rebuild of
// it) whose entries the store's kind cannot read back. A kv store's
// journal is folded with kvwire on every read (kv.go), so one entry that
// is not a kvwire entry would turn every later read of the namespace into
// a 500 (issue #1046), and an entry whose key or metadata KV's rules
// refuse could be listed but never read or deleted (issue #998):
// kvwire.CheckEntry refuses both, here and at hostd's host API. The
// platform's own writers (hostd's KV module, kvAppend) check and then
// encode with kvwire, so they pass. Other kinds are opaque to mgmt and are
// not checked.
func checkStoreEntries(kind string, entries []StoreEntryIn) error {
	if kind != kvwire.Kind {
		return nil
	}
	for i, e := range entries {
		if err := kvwire.CheckEntry(e.Data); err != nil {
			return errf(400, "bad_request", "entries[%d]: %v", i, err)
		}
	}
	return nil
}
