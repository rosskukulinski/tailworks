//go:build linux

package helper

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// fakeVols stands in for the dm-crypt volume store: attach blocks until
// the test lets it return, and busy records what is attached and not yet
// released (the real store's busy entry, mapping, loop device and flock).
type fakeVols struct {
	mu      sync.Mutex
	busy    map[string]bool
	entered chan struct{} // closed once attach has started
	proceed chan struct{} // attach returns once this is closed
}

func newFakeVols() *fakeVols {
	return &fakeVols{busy: map[string]bool{}, entered: make(chan struct{}), proceed: make(chan struct{})}
}

func (v *fakeVols) attach(_ *os.File, req *helperapi.Volume, _ int, dmName string) (*attached, error) {
	v.mu.Lock()
	v.busy[req.Name] = true
	v.mu.Unlock()
	close(v.entered)
	<-v.proceed
	return &attached{name: req.Name, mapper: "/dev/mapper/" + dmName}, nil
}

func (v *fakeVols) release(a *attached) error {
	v.mu.Lock()
	delete(v.busy, a.name)
	v.mu.Unlock()
	return nil
}

func (v *fakeVols) busyNames() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	var names []string
	for n := range v.busy {
		names = append(names, n)
	}
	return names
}

// TestAttachReleasesOnConcurrentCleanup (#892, security ledger
// H-vmhelper-attach-race): the VMM exits while attach is opening the
// workload's volume. The exit path (wait → cleanup → releaseVolume) ran
// once, saw no volume, and the one attach then published stayed attached
// (busy, mapped, locked) until the helper restarted. Now attach publishes
// the volume under the session's lock and, finding the session already
// cleaned, releases it itself and fails the attach; a cleanup that comes
// after the publish releases it as before. Runs without root: the store is
// a fake, and cleanup's host-side steps are no-ops for a session that
// never started a VMM.
func TestAttachReleasesOnConcurrentCleanup(t *testing.T) {
	for _, cleanupFirst := range []bool{true, false} {
		name := "cleanup after attach"
		if cleanupFirst {
			name = "cleanup during attach"
		}
		t.Run(name, func(t *testing.T) {
			vols := newFakeVols()
			s := &Server{
				log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
				vols:     vols,
				slots:    map[int]bool{},
				sessions: map[string]*session{},
			}
			sess := &session{
				s:      s,
				id:     "twt-0",
				slot2:  true,
				chroot: filepath.Join(t.TempDir(), "jail", "root"),
				cgroup: "tw-vmt-does-not-exist/twt-0",
				done:   make(chan struct{}),
			}
			req := &helperapi.Volume{Name: "tenant/do", Epoch: 1, Key: make([]byte, 32)}
			type result struct {
				resp helperapi.Response
				err  error
			}
			done := make(chan result, 1)
			go func() {
				resp, err := sess.attach(nil, req)
				done <- result{resp, err}
			}()
			select {
			case <-vols.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("attach never reached the volume store")
			}
			if cleanupFirst {
				sess.cleanup() // the VMM exited: must not wait for attach
				close(vols.proceed)
			} else {
				close(vols.proceed)
				r := <-done
				done <- r
				sess.cleanup()
			}
			var r result
			select {
			case r = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("attach did not return")
			}
			if cleanupFirst && r.err == nil {
				t.Errorf("attach succeeded on a session whose VMM had exited: %+v", r.resp)
			}
			if busy := vols.busyNames(); len(busy) != 0 {
				t.Fatalf("after cleanup, volumes still attached: %v", busy)
			}
			sess.cleanup() // idempotent
			if busy := vols.busyNames(); len(busy) != 0 {
				t.Fatalf("a second cleanup: volumes attached: %v", busy)
			}
		})
	}
}
