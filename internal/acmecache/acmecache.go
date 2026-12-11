// Package acmecache lets real-tailnet test runs share one Let's Encrypt
// account, and the certificates it gets, across runs (issue #790).
//
// tailscaled keeps a node's ACME account key and certificates in
// <state dir>/certs, and registers a new Let's Encrypt account the first
// time a node without a key asks for a certificate. Test nodes are new every
// run (fresh state dirs, ephemeral keys, deleted by ID afterwards), so each
// one registered its own account, and a few runs from one IP used up Let's
// Encrypt's 10 registrations per IP per 3 hours. Names that are the same
// every run (a suite's Service, such as svc:ttest-svc-hello) also got a new
// certificate each run, and a few runs used up the 5 certificates per name
// per week. Both limits make the certificate request hang: the ACME client
// waits out the 429's Retry-After without logging it.
//
// With the hook on, Link makes a node's certs directory a symlink to the
// cache before the node starts. Every test node then uses the same, already
// registered, account (tailscaled logs "already had ACME account." instead
// of "registered ACME account.") and finds a still-valid certificate for a
// name an earlier run got. Only the certs directory is shared: node keys,
// devices and auth keys stay per run, so there is no stale node state to
// handle. tailscaled writes each file atomically and checks a cached
// certificate's name and validity before it uses it, renewing one that is
// due.
//
// The hook (only a `-tags twtestacme` build turns it on: hook_on.go):
//
//	TW_TEST_ACME_CACHE=<dir>   the shared certs directory, created on first
//	                           use. Unset or empty: no sharing.
//
// e2e/cliflow builds its binaries with the tag and sets the variable to
// TestCache() for runs against Tailscale's control. In-process tests call
// LinkFrom(TestCache(), dir) directly.
package acmecache

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Env names the cache directory (see the package doc).
const Env = "TW_TEST_ACME_CACHE"

// keyName is tailscaled's file name for the account key
// (tailscale.com/feature/acme, certstore.go).
const keyName = "acme-account.key.pem"

// pruneAge: cached certificates (and their keys) not rewritten for this
// long are removed. Let's Encrypt certificates last at most 90 days, and
// tailscaled rewrites a certificate when it renews it, so these are expired
// ones, mostly for per-run node names.
const pruneAge = 100 * 24 * time.Hour

// hook is true in a twtestacme build (hook_on.go).
var hook bool

// DefaultCache is the cache the e2e harnesses use:
// $XDG_CACHE_HOME/tailworks-e2e/acme, else ~/.cache/tailworks-e2e/acme.
// Empty when neither can be found.
func DefaultCache() string {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "tailworks-e2e", "acme")
}

// TestCache is the cache a real-tailnet test uses: $TW_TEST_ACME_CACHE when
// set (empty turns sharing off), else DefaultCache.
func TestCache() string {
	if d, set := os.LookupEnv(Env); set {
		return d
	}
	return DefaultCache()
}

// Link shares $TW_TEST_ACME_CACHE as the certs directory of the tsnet state
// dir dir, before the node starts. Without the hook or the variable it does
// nothing. An error only means the node keeps its own certs directory, as
// without the hook.
func Link(dir string) error {
	if !hook {
		return nil
	}
	return LinkFrom(os.Getenv(Env), dir)
}

// LinkFrom makes <dir>/certs a symlink to cache, which it creates (with an
// account key) on first use. A node that already has a certs directory (a
// restart with its saved state) keeps it. An empty cache does nothing.
func LinkFrom(cache, dir string) error {
	if cache == "" {
		return nil
	}
	cache, err := filepath.Abs(cache)
	if err != nil {
		return err
	}
	certs := filepath.Join(dir, "certs")
	if _, err := os.Lstat(certs); err == nil {
		return nil
	}
	if err := ensureKey(cache); err != nil {
		return err
	}
	prune(cache, time.Now())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Symlink(cache, certs); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// ensureKey creates the cache and its account key if there is none.
// tailscaled would create the key itself, but only under an in-process
// lock: two processes starting at once would each register an account.
// Here the first process's key wins.
func ensureKey(cache string) error {
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	path := filepath.Join(cache, keyName)
	if b, err := os.ReadFile(path); err == nil {
		if blk, _ := pem.Decode(b); blk == nil || blk.Type != "EC PRIVATE KEY" {
			return fmt.Errorf("%s: not an EC PRIVATE KEY PEM", path)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return err
	}
	// The same encoding tailscaled writes (encodeECDSAKey).
	return writeNew(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

// prune removes certificates and keys not rewritten for pruneAge. Errors
// are ignored: an old file left behind costs nothing.
func prune(cache string, now time.Time) {
	for _, pat := range []string{"*.crt", "*.key"} {
		m, _ := filepath.Glob(filepath.Join(cache, pat))
		for _, p := range m {
			if fi, err := os.Stat(p); err == nil && now.Sub(fi.ModTime()) > pruneAge {
				os.Remove(p)
			}
		}
	}
}

// writeNew writes b to path (0600) unless path exists: a temp file, then a
// hard link, which fails if another process got there first (its file wins).
func writeNew(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".acmecache-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp, path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
