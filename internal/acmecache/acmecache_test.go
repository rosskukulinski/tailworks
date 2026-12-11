package acmecache

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLinkFromSharesCertsDir(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	a, b := t.TempDir(), filepath.Join(t.TempDir(), "not-yet")
	for _, d := range []string{a, b} {
		if err := LinkFrom(cache, d); err != nil {
			t.Fatal(err)
		}
		if got, err := os.Readlink(filepath.Join(d, "certs")); err != nil || got != cache {
			t.Fatalf("%s/certs -> %q, %v; want %s", d, got, err, cache)
		}
	}
	key, err := os.ReadFile(filepath.Join(cache, keyName))
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(key)
	if blk == nil || blk.Type != "EC PRIVATE KEY" {
		t.Fatal("cache key is not an EC PRIVATE KEY PEM")
	}
	if _, err := x509.ParseECPrivateKey(blk.Bytes); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(cache, keyName)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", fi.Mode())
	}
	if fi, _ := os.Stat(cache); fi.Mode().Perm() != 0o700 {
		t.Fatalf("cache mode %v", fi.Mode())
	}
	// What one node writes (tailscaled's MkdirAll + atomic write) the next finds.
	if err := os.MkdirAll(filepath.Join(a, "certs"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(a, "certs", "x.ts.net.crt"), []byte("c"), 0o600)
	if got, _ := os.ReadFile(filepath.Join(b, "certs", "x.ts.net.crt")); string(got) != "c" {
		t.Fatalf("b sees %q", got)
	}
	// Tearing a node down removes the link, not the cache.
	os.RemoveAll(a)
	if _, err := os.Stat(filepath.Join(cache, keyName)); err != nil {
		t.Fatal(err)
	}
}

func TestLinkFromKeepsNodeCertsDir(t *testing.T) {
	cache, dir := filepath.Join(t.TempDir(), "cache"), t.TempDir()
	os.MkdirAll(filepath.Join(dir, "certs"), 0o700)
	if err := LinkFrom(cache, dir); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(filepath.Join(dir, "certs")); fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("replaced the node's own certs dir")
	}
	if _, err := os.Stat(cache); err == nil {
		t.Fatal("created the cache for a node that didn't need it")
	}
}

func TestLinkFromConcurrentFirstUse(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	var wg sync.WaitGroup
	for range 8 {
		d := t.TempDir()
		wg.Go(func() {
			if err := LinkFrom(cache, d); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	m, _ := filepath.Glob(filepath.Join(cache, "*"))
	if len(m) != 1 {
		t.Fatalf("cache holds %v, want just the key", m)
	}
}

func TestLinkFromRejectsBadKey(t *testing.T) {
	cache := t.TempDir()
	os.WriteFile(filepath.Join(cache, keyName), []byte("junk"), 0o600)
	if err := LinkFrom(cache, t.TempDir()); err == nil {
		t.Fatal("linked a cache with a junk account key")
	}
}

func TestPrune(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	old := now.Add(-pruneAge - time.Hour)
	for _, n := range []string{"old.ts.net.crt", "old.ts.net.key", "new.ts.net.crt", keyName} {
		os.WriteFile(filepath.Join(cache, n), nil, 0o600)
	}
	for _, n := range []string{"old.ts.net.crt", "old.ts.net.key", keyName} {
		os.Chtimes(filepath.Join(cache, n), old, old)
	}
	prune(cache, now)
	for n, want := range map[string]bool{"old.ts.net.crt": false, "old.ts.net.key": false, "new.ts.net.crt": true, keyName: true} {
		if _, err := os.Stat(filepath.Join(cache, n)); (err == nil) != want {
			t.Errorf("%s: present %v, want %v", n, err == nil, want)
		}
	}
}

func TestLinkOffWithoutHook(t *testing.T) {
	if hook {
		t.Skip("built with twtestacme")
	}
	t.Setenv(Env, filepath.Join(t.TempDir(), "cache"))
	dir := t.TempDir()
	if err := Link(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "certs")); err == nil {
		t.Fatal("a production build linked a node's certs dir")
	}
}

func TestTestCache(t *testing.T) {
	t.Setenv(Env, "/x")
	if got := TestCache(); got != "/x" {
		t.Fatalf("TestCache with %s=/x: %q", Env, got)
	}
	t.Setenv(Env, "")
	if got := TestCache(); got != "" {
		t.Fatalf("TestCache with %s empty: %q", Env, got)
	}
	if err := LinkFrom("", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	os.Unsetenv(Env)
	t.Setenv("XDG_CACHE_HOME", "/c")
	if got := TestCache(); got != filepath.Join("/c", "tailworks-e2e", "acme") {
		t.Fatalf("TestCache unset: %q", got)
	}
}
