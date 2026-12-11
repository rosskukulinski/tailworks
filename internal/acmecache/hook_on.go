//go:build twtestacme

package acmecache

// A test build shares $TW_TEST_ACME_CACHE as each node's certs directory
// (acmecache.go). A production build doesn't include this file, so it never
// does.
func init() { hook = true }
