//go:build twtestpanic

package hostd

import (
	"fmt"
	"os"
	"strings"
)

// testPanicHook is the fault injector of TestPanicIsolation
// (panicguard_test.go, issue #896): it runs at the top of every
// guardHandler request and every guard call, and panics when
// TW_TEST_PANIC_HOSTD is "<tenantID>/<role>" for this tenant and role
// (the roles are panicguard.go's constants). A release build compiles
// testpanic_nohook.go, so the hook exists only in a `-tags twtestpanic`
// test build; without the variable it does nothing.
//
// netd's hook (netd/testpanic_hook.go, the e2e/dataplane FMEA nemesis) is
// armed by TW_TEST_PANIC_TENANT and panics in a registry's join goroutine,
// which recovers nothing by design (see panicguard.go): the two are
// independent.
func testPanicHook(role, tenantID string) {
	v := os.Getenv("TW_TEST_PANIC_HOSTD")
	if v == "" {
		return
	}
	tid, r, ok := strings.Cut(v, "/")
	if !ok || tid != tenantID || r != role {
		return
	}
	panic(fmt.Sprintf("twtestpanic: injected panic in tenant %s's %s goroutine", tenantID, role))
}
