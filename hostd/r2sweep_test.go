package hostd_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/r2"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// TestR2GC covers both halves of R2's garbage collector with the fs
// backend: an overwritten object's blob outlives the overwrite by the
// grace (#666: a get that read the index before it still finds its
// bytes), and the sweep deletes old blobs no index names (#580: such as
// those a workload left on a host it moved away from), never a
// referenced one or a young one. (Against the real mgmt: the R2 data-plane
// loop, make e2e-dataplane-r2, whose fs hosts sweep through it; kept out of
// TestRealMgmtStores, whose parallel bodies are timing-sensitive, #392.)
func TestR2GC(t *testing.T) {
	t.Parallel()
	testR2GC(t, hostdtest.BackendFake)
}

func testR2GC(t *testing.T, backend string) {
	const grace = 3 * time.Second
	blobDir := t.TempDir()
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}}, onBackend(backend, func(o *hostdtest.Options) {
		o.R2 = &r2.FS{Root: blobDir}
		o.R2GC = r2.GCOptions{Grace: grace, SweepMinAge: time.Hour}
	}))
	e := s.e
	dep := e.Deploy(hostdtest.Fixture("r2probe"), "r2probe", nil)
	wl := e.WaitActive("r2probe", dep, 60*time.Second)
	s.waitPeer(wl.IP)
	base := "http://" + wl.IP
	bucketDir := filepath.Join(blobDir, "t", e.TenantID, "w", "r2probe", "b", "main")
	blobs := func() map[string]bool {
		m := map[string]bool{}
		ents, _ := os.ReadDir(bucketDir)
		for _, d := range ents {
			if r2.ValidID(d.Name()) {
				m[d.Name()] = true
			}
		}
		return m
	}
	waitBlobs := func(n int, why string) map[string]bool {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for len(blobs()) != n {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d blobs, want %d", why, len(blobs()), n)
			}
			time.Sleep(50 * time.Millisecond)
		}
		return blobs()
	}

	r2op(t, s, base, map[string]any{"op": "put", "key": "k", "value": "one"})
	first := waitBlobs(1, "after the first put")
	r2op(t, s, base, map[string]any{"op": "put", "key": "k", "value": "two"})
	// The bound is the behaviour under test: the old blob is still there
	// right after the overwrite (well inside the 3 s grace) ...
	time.Sleep(200 * time.Millisecond)
	for id := range first {
		if !blobs()[id] {
			t.Fatal("the overwritten blob was deleted before the grace")
		}
	}
	// ... and goes after it.
	waitBlobs(1, "after the grace")
	r2op(t, s, base, map[string]any{"op": "put", "key": "keep", "value": "kept"})
	live := waitBlobs(2, "after a second key")

	// Blobs no index names: one old (left by an earlier stay on this
	// host), one young (as a put's blob before its index row lands).
	old, young := r2.NewID(), r2.NewID()
	for _, id := range []string{old, young} {
		if err := os.WriteFile(filepath.Join(bucketDir, id), []byte("left"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	for id := range live {
		os.Chtimes(filepath.Join(bucketDir, id), past, past)
	}
	os.Chtimes(filepath.Join(bucketDir, old), past, past)

	st := e.Host.R2SweepNow(context.Background())
	if st.Swept != 1 || st.Old != 3 || st.Recently != 1 || st.Unsure != 0 {
		t.Fatalf("sweep: %+v, want 3 old blobs asked about, 1 unreferenced, 1 young", st)
	}
	got := waitBlobs(3, "after the sweep and its grace")
	if got[old] || !got[young] {
		t.Fatalf("after the sweep: %v; want %s gone and %s kept", got, old, young)
	}
	for _, kv := range [][2]string{{"k", "two"}, {"keep", "kept"}} {
		if g := r2op(t, s, base, map[string]any{"op": "get", "key": kv[0]}); g["text"] != kv[1] {
			t.Fatalf("get %s after the sweep: %v", kv[0], g)
		}
	}

	// A bucket mgmt has no store for (deleted, or never written) names
	// nothing: its old blobs go.
	orphanDir := filepath.Join(blobDir, "t", e.TenantID, "w", "r2probe", "b", "other")
	os.MkdirAll(orphanDir, 0o700)
	orphan := r2.NewID()
	os.WriteFile(filepath.Join(orphanDir, orphan), []byte("x"), 0o600)
	os.Chtimes(filepath.Join(orphanDir, orphan), past, past)
	if st := e.Host.R2SweepNow(context.Background()); st.Swept != 1 {
		t.Fatalf("sweep of a bucket without a store: %+v", st)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(orphanDir, orphan)); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a blob of a bucket without a store was not swept")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := len(blobs()); n != 3 || strings.Contains(strings.Join(filesUnder(t, bucketDir), ","), old) {
		t.Fatalf("bucket main after the second sweep: %d blobs", n)
	}
}
