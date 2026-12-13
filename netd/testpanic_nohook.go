//go:build !twtestpanic

package netd

// testPanicHook is the release build's no-op; see testpanic_hook.go.
func testPanicHook(stateRoot, objectID string) {}
