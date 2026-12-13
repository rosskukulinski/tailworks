//go:build !twtestpanic

package hostd

// testPanicHook is the release build's no-op; see testpanic_hook.go.
func testPanicHook(role, tenantID string) {}
