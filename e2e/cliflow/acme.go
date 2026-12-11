package cliflow

import (
	"os"
	"slices"
	"strings"

	"github.com/rosskukulinski/tailworks/internal/acmecache"
)

// acmeTags adds twtestacme to a build's tags: every node tw-mgmt and
// tw-hostd start can then share one cached Let's Encrypt account and its
// certificates (internal/acmecache, #790).
func acmeTags(tags string) string {
	if tags == "" {
		return "twtestacme"
	}
	return tags + ",twtestacme"
}

// acmeCacheFor turns on the shared ACME account for a command that names
// Tailscale's control (tw up --control-url): its tw-mgmt and tw-hostd, and
// any process the test starts after it, inherit TW_TEST_ACME_CACHE. Each
// new test node would otherwise register its own account (a few runs from
// one IP exhaust Let's Encrypt's 10 registrations per 3 hours) and get a new
// certificate for a name every run uses (5 per week). Setting the variable,
// even to "", keeps the caller's choice.
func acmeCacheFor(args []string) {
	if _, set := os.LookupEnv(acmecache.Env); set {
		return
	}
	if !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "https://controlplane.tailscale.com") }) {
		return
	}
	os.Setenv(acmecache.Env, acmecache.TestCache())
}
