package netd

import (
	"net/http"
	"time"
)

// IsUpgrade and IsIdentityHeader are the ingress decisions the public
// ingress property tests check the upstream's view against
// (public_props_test.go, #951).
func IsUpgrade(r *http.Request) bool { return isUpgrade(r) }

func IsIdentityHeader(k string) bool { return isIdentityHeader(k) }

// SetPublicRejectWindow shortens the reject-summary window for tests.
func SetPublicRejectWindow(d time.Duration) (restore func()) {
	old := publicRejectWindow
	publicRejectWindow = d
	return func() { publicRejectWindow = old }
}

// ErrNoTailnetCerts is the tailnet_https_unavailable refusal (tests inject
// it: testcontrol reports certificate domains it can't issue for).
var ErrNoTailnetCerts = errNoTailnetCerts

// CheckTailnetCerts is the default certificate source's status check.
var CheckTailnetCerts = checkTailnetCerts
