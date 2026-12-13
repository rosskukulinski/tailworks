package mgmt

import (
	"fmt"
	"reflect"
)

// Optional store capabilities (issue #906).
//
// Store is what every backend must provide. The interfaces below are the
// capabilities Mgmt discovers at run time with a type assertion on its
// store (`m.store.(upgradeStore)`), so a feature could land without
// growing Store. The cost: a store that lacks one loses the feature
// silently (the assertion fails and the code path answers "not
// supported"), and a renamed or mistyped store method still compiled.
//
// The assertions make *SQLStore, the production store on SQLite and
// Postgres, fail to compile instead. storeCapabilities lists the same
// interfaces for Start's log line and TestStoreImplementsAll, which also
// checks the store a test configures (a wrapper that embeds the Store
// interface rather than *SQLStore drops every capability).
//
// Adding one: declare the interface next to the code that asserts it,
// then add it to both lists here, one per line, in sorted order.
// TestStoreCapabilitiesListed fails on an assertion whose interface is
// missing here, and on an anonymous interface asserted on the store.

var _ StoreClock = (*SQLStore)(nil)
var _ auditPruner = (*SQLStore)(nil)
var _ cronLastStore = (*SQLStore)(nil)
var _ custodyIndexStore = (*SQLStore)(nil)
var _ deployHistoryStore = (*SQLStore)(nil)
var _ doReplicationStore = (*SQLStore)(nil)
var _ doStoragePurgeStore = (*SQLStore)(nil)
var _ hostCordonStore = (*SQLStore)(nil)
var _ nameLocker = (*SQLStore)(nil)
var _ poolStore = (*SQLStore)(nil)
var _ publicNameStore = (*SQLStore)(nil)
var _ queueStore = (*SQLStore)(nil)
var _ reapStore = (*SQLStore)(nil)
var _ retiredJournalPurger = (*SQLStore)(nil)
var _ schemaStatusStore = (*SQLStore)(nil)
var _ storeDegradedJournal = (*SQLStore)(nil)
var _ storeJournal = (*SQLStore)(nil)
var _ storeRejournalJournal = (*SQLStore)(nil)
var _ storeRetireJournal = (*SQLStore)(nil)
var _ tenantPurgeStore = (*SQLStore)(nil)
var _ throttleStore = (*SQLStore)(nil)
var _ upgradeStore = (*SQLStore)(nil)
var _ usageStore = (*SQLStore)(nil)
var _ warmKeyStore = (*SQLStore)(nil)
var _ workloadDataStore = (*SQLStore)(nil)
var _ workloadForgetStore = (*SQLStore)(nil)

// storeCapability names an optional store interface for reflection.
type storeCapability struct {
	name string
	typ  reflect.Type
}

// storeCapabilities is every optional interface above, by name.
var storeCapabilities = []storeCapability{
	{"StoreClock", reflect.TypeFor[StoreClock]()},
	{"auditPruner", reflect.TypeFor[auditPruner]()},
	{"cronLastStore", reflect.TypeFor[cronLastStore]()},
	{"custodyIndexStore", reflect.TypeFor[custodyIndexStore]()},
	{"deployHistoryStore", reflect.TypeFor[deployHistoryStore]()},
	{"doReplicationStore", reflect.TypeFor[doReplicationStore]()},
	{"doStoragePurgeStore", reflect.TypeFor[doStoragePurgeStore]()},
	{"hostCordonStore", reflect.TypeFor[hostCordonStore]()},
	{"nameLocker", reflect.TypeFor[nameLocker]()},
	{"poolStore", reflect.TypeFor[poolStore]()},
	{"publicNameStore", reflect.TypeFor[publicNameStore]()},
	{"queueStore", reflect.TypeFor[queueStore]()},
	{"reapStore", reflect.TypeFor[reapStore]()},
	{"retiredJournalPurger", reflect.TypeFor[retiredJournalPurger]()},
	{"schemaStatusStore", reflect.TypeFor[schemaStatusStore]()},
	{"storeDegradedJournal", reflect.TypeFor[storeDegradedJournal]()},
	{"storeJournal", reflect.TypeFor[storeJournal]()},
	{"storeRejournalJournal", reflect.TypeFor[storeRejournalJournal]()},
	{"storeRetireJournal", reflect.TypeFor[storeRetireJournal]()},
	{"tenantPurgeStore", reflect.TypeFor[tenantPurgeStore]()},
	{"throttleStore", reflect.TypeFor[throttleStore]()},
	{"upgradeStore", reflect.TypeFor[upgradeStore]()},
	{"usageStore", reflect.TypeFor[usageStore]()},
	{"warmKeyStore", reflect.TypeFor[warmKeyStore]()},
	{"workloadDataStore", reflect.TypeFor[workloadDataStore]()},
	{"workloadForgetStore", reflect.TypeFor[workloadForgetStore]()},
}

// missingStoreCapabilities lists the optional interfaces st does not
// implement, in storeCapabilities order. Empty for *SQLStore.
func missingStoreCapabilities(st Store) []string {
	t := reflect.TypeOf(st)
	var missing []string
	for _, c := range storeCapabilities {
		if t == nil || !t.Implements(c.typ) {
			missing = append(missing, c.name)
		}
	}
	return missing
}

// logStoreCapabilities, once at Start: which store this replica runs on
// and, as a warning, every optional capability it lacks, since each one
// is a feature that is silently off.
func (m *Mgmt) logStoreCapabilities() {
	missing := missingStoreCapabilities(m.store)
	attrs := []any{"store", fmt.Sprintf("%T", m.store), "capabilities", len(storeCapabilities) - len(missing)}
	if len(missing) > 0 {
		m.log.Warn("store lacks optional capabilities; their features are off", append(attrs, "missing", missing)...)
		return
	}
	m.log.Info("store capabilities complete", attrs...)
}
