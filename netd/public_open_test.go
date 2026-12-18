package netd_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// TestSetPublicEnabledConcurrentListensOnce (#1131): concurrent opens of a
// public node's listener (netd's own on ready, hostd's retry of a listener
// that is not open yet, tw expose on) listen once. Each used to call
// PublicListen and keep the first listener, closing the others; on a real
// node the second ListenFunnel fails "listener already open" and the
// node's error said its listener had failed while it was serving.
func TestSetPublicEnabledConcurrentListensOnce(t *testing.T) {
	e := newPubEnv(t, netd.PublicOptions{Routes: []string{"/*"}, Limits: limits(nil)}, nil)
	if e.reg.Get(pubID).PublicListening() {
		t.Fatal("a node created with Enabled false is listening")
	}
	e.mu.Lock()
	e.listenDelay = 50 * time.Millisecond // every caller is inside openPublic at once
	e.mu.Unlock()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() { errs <- e.reg.SetPublicEnabled(pubID, true) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("SetPublicEnabled(true): %v", err)
		}
	}
	e.mu.Lock()
	opens := e.opens
	e.mu.Unlock()
	if opens != 1 {
		t.Errorf("listener opened %d times by 8 concurrent SetPublicEnabled(true), want 1", opens)
	}
	// The one listener opened is the one serving.
	if resp, _ := do(t, e.client(defaultSrc()), "GET", e.url("/x"), nil, nil); resp.StatusCode != http.StatusOK {
		t.Errorf("after concurrent expose on: %d", resp.StatusCode)
	}
}
