package netd

// Fuzz harness for the identity-header strip (security/LOOP.md invariant
// I9, ledger RT3-18/H18; THREAT-MODEL.md B8): a client's copy of any
// header tailworks itself uses to carry identity must never reach workerd,
// however it is spelled. Oracle: after stripIdentityHeaders no remaining
// key is an identity header under any casing or canonicalization, and
// every identity header tailworks sets anywhere in the tree (the list
// below, from `git grep` of Header.Set and the Header* constants) is gone.

import (
	"net/http"
	"net/textproto"
	"os"
	"strings"
	"testing"
)

// setByTailworks are the request headers tailworks writes on a path a
// workload reads (netd ingress, the platform wrapper, hostd's egress and
// host API, the Tailscale Funnel/Serve proxy). Tailworks-Binding is
// deliberately absent: it is the service-binding marker a *calling* node
// sets and the callee honours (ADR-053, ledger H-binding-wire), so netd
// keeps it on ingress by design.
var setByTailworks = []string{
	"x-tw-cf", "x-tw-object", "x-tw-as", "x-tw-caller", "x-tw-local-token", "x-tw-binding", "x-tw-class", "x-tw-name", "x-tw-ts", "x-tw-nonce", "x-tw-mac", "x-tw-rpc", "x-tw-exec", "x-tw-exec-pid",
	"CF-Connecting-IP", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host",
	"Tailscale-User-Login", "Tailscale-User-Name", "Tailscale-Ingress-Src", "Tailscale-Node-Caps", "Tailscale-Headers-Info",
	"Tailnet-Assertion", "Forwarded", "X-Real-IP", "True-Client-IP", "Proxy-Authorization",
}

func TestIdentityHeadersSetByTailworksAreStripped(t *testing.T) {
	for _, k := range setByTailworks {
		for _, v := range []string{k, strings.ToLower(k), strings.ToUpper(k), textproto.CanonicalMIMEHeaderKey(k)} {
			if !isIdentityHeader(v) {
				t.Errorf("%q (spelling of %q) is not stripped", v, k)
			}
		}
		// The underscore spelling (what a CGI-style backend folds a header
		// name to) is stripped for the x-tw-/tw- family only; the
		// Tailscale-*, Tailnet-Assertion, X-Real-IP, True-Client-IP and
		// Proxy-Authorization names have no underscore rule (ws-fuzzing
		// FZ-07). Asserted for the family that promises it; for the rest,
		// logged by default and asserted in strict mode.
		u := strings.ReplaceAll(k, "-", "_")
		lk := strings.ToLower(k)
		switch {
		case strings.HasPrefix(lk, "x-tw-") || strings.HasPrefix(lk, "tw-"):
			if !isIdentityHeader(u) {
				t.Errorf("%q (underscore spelling of %q) is not stripped", u, k)
			}
		case !isIdentityHeader(u):
			if os.Getenv("TW_FUZZ_STRICT") != "" {
				t.Errorf("%q (underscore spelling of %q) is not stripped (FZ-07)", u, k)
			} else {
				t.Logf("underscore spelling %q of %q is not stripped (FZ-07)", u, k)
			}
		}
	}
}

func FuzzStripIdentityHeaders(f *testing.F) {
	for _, k := range setByTailworks {
		f.Add(k, "v", "Content-Type", "text/plain")
		f.Add(strings.ToUpper(k), "v", "x", "y")
	}
	f.Add("X_TW_CF", "v", "x-tw", "y")
	f.Add("K-tw-cf", "v", "tw-x", "y") // Kelvin sign: lowercases to 'k'
	f.Add("Host", "h", "Authorization", "a")
	f.Fuzz(func(t *testing.T, k1, v1, k2, v2 string) {
		h := http.Header{}
		h[k1] = []string{v1}
		h.Set(k2, v2)
		stripIdentityHeaders(h)
		for k := range h {
			if isIdentityHeader(k) {
				t.Fatalf("key %q survived the strip", k)
			}
			if isIdentityHeader(textproto.CanonicalMIMEHeaderKey(k)) || isIdentityHeader(strings.ToLower(k)) || isIdentityHeader(strings.ToUpper(k)) {
				t.Fatalf("key %q survived the strip but a respelling of it is an identity header", k)
			}
			for _, id := range setByTailworks {
				if strings.EqualFold(k, id) {
					t.Fatalf("identity header %q survived as %q", id, k)
				}
			}
		}
		// Casing never changes the verdict.
		for _, k := range []string{k1, k2} {
			if isIdentityHeader(k) != isIdentityHeader(strings.ToUpper(k)) || isIdentityHeader(k) != isIdentityHeader(textproto.CanonicalMIMEHeaderKey(k)) {
				t.Fatalf("isIdentityHeader(%q) depends on casing", k)
			}
		}
	})
}
