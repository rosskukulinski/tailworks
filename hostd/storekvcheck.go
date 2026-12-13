package hostd

// The kv journal check, host side (issue #998). The platform's KV module
// (gen/js/kv.js) checks a key and its metadata before it encodes an
// entry, so an entry that fails kvwire.CheckEntry was not written by it.
// mgmt's store API refuses such an entry too (mgmt/stores_kvcheck.go,
// issues #1046 and #998); this refuses it at the host API, before it
// leaves the host, with the same answer.

import (
	"fmt"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/kvwire"
)

// checkStoreAppend refuses an append to a kv store whose entries KV cannot
// read back, naming the first bad entry (400 bad_request, "entries[i]:
// kvwire: …", as mgmt does). Other kinds are opaque and pass untouched.
func checkStoreAppend(kind string, entries []mgmtapi.StoreEntryIn) *apiError {
	if kind != kvwire.Kind {
		return nil
	}
	for i, e := range entries {
		if err := kvwire.CheckEntry(e.Data); err != nil {
			return &apiError{Code: "bad_request", Detail: fmt.Sprintf("entries[%d]: %v", i, err)}
		}
	}
	return nil
}
