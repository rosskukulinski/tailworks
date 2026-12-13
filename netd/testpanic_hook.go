//go:build twtestpanic

package netd

import (
	"fmt"
	"os"
	"strings"
)

// testPanicHook is the fault injector of the e2e/dataplane FMEA panic
// nemesis (nemesis_fmea_test.go, issue #904): it runs at the top of every
// object join goroutine and panics in the registry of the tenant named by
// TW_TEST_PANIC_TENANT (a registry's StateRoot is <tenant dir>/nodes, so the
// tenant ID is a path element of it). A release build compiles
// testpanic_nohook.go, so the hook exists only in a `-tags twtestpanic`
// test build; without the variable it does nothing.
//
// What a panic in one tenant's goroutine does to the other tenants of the
// process is the subject of #896.
func testPanicHook(stateRoot, objectID string) {
	tid := os.Getenv("TW_TEST_PANIC_TENANT")
	if tid == "" {
		return
	}
	sep := string(os.PathSeparator)
	if !strings.Contains(sep+stateRoot+sep, sep+tid+sep) {
		return
	}
	panic(fmt.Sprintf("twtestpanic: injected panic in tenant %s's registry join goroutine (object %s)", tid, objectID))
}
