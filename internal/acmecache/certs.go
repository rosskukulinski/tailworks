package acmecache

import (
	"log/slog"
	"os"
	"sync"
)

// CertsEnv opts a test run in to Let's Encrypt certificates (#1060).
//
// Every certificate a test node gets counts against Let's Encrypt's limit of
// 50 new certificates per registered domain per week, and ts.net is a public
// suffix, so each test tailnet is its own registered domain. A few runs that
// each get certificates for new node names used the week up, and every
// later request hung. So test runs get no certificates unless they ask:
//
//	TW_TEST_ACME=1   a twtestacme build prefetches certificates (mgmt's own
//	                 node, public and tailnet.https nodes), and the tests
//	                 that need a certificate run instead of skipping.
//
// The weekly .github/workflows/letsencrypt.yml sets it; nothing else does.
// A production build (no twtestacme tag) never reads it: it always
// prefetches.
const CertsEnv = "TW_TEST_ACME"

// SkipReason is the skip message of a test that needs a certificate.
const SkipReason = "needs Let's Encrypt certificates: set " + CertsEnv + "=1 (the weekly letsencrypt.yml workflow runs it; #1060)"

// TestCerts reports whether this run may get certificates: TW_TEST_ACME=1.
func TestCerts() bool { return os.Getenv(CertsEnv) == "1" }

// CertsAllowed reports whether this process may request certificates on its
// own initiative (a prefetch): always in a production build, and in a
// twtestacme build only with TW_TEST_ACME=1.
func CertsAllowed() bool { return !hook || TestCerts() }

var skipLogOnce sync.Once

// SkipPrefetch reports whether a certificate prefetch should not run
// (!CertsAllowed), and logs that once per process, at info.
func SkipPrefetch(log *slog.Logger) bool {
	if CertsAllowed() {
		return false
	}
	skipLogOnce.Do(func() {
		if log != nil {
			log.Info("test build: no HTTPS certificate prefetch (set " + CertsEnv + "=1 to get certificates; #1060)")
		}
	})
	return true
}

// CertTailnetEnv names the dedicated certificate tailnet, "tailnet 3"
// (#1060): letsencrypt.yml runs the certificate suites there, so their
// certificates count against its own Let's Encrypt budget, not tailnet 1's.
const CertTailnetEnv = "TW_E2E_TAILNET3"

// CertTailnet reports whether tailnet is the dedicated certificate tailnet
// of a run that gets certificates (TW_TEST_ACME=1 and TW_E2E_TAILNET3 names
// it). A certificate suite allows it next to its own allow list.
func CertTailnet(tailnet string) bool {
	return TestCerts() && tailnet != "" && tailnet == os.Getenv(CertTailnetEnv)
}

// Skipper is the part of testing.TB that SkipWithoutCerts uses (this
// package is in production binaries, so it doesn't import testing).
type Skipper interface {
	Helper()
	Skip(args ...any)
}

// SkipWithoutCerts skips a test that needs a Let's Encrypt certificate
// unless TW_TEST_ACME=1.
func SkipWithoutCerts(t Skipper) {
	t.Helper()
	if !TestCerts() {
		t.Skip(SkipReason)
	}
}
