//go:build linux

package helper

import (
	"os"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// A session's volume is published to the exit path under a lock (#892,
// security ledger H-vmhelper-attach-race). attach opens the volume (loop
// device, dm-crypt mapping, flock: seconds of cryptsetup) while the VMM
// runs; if the VMM exits meanwhile, wait → cleanup → releaseVolume runs
// once, and before this it saw no volume yet, so the one attach then set
// was never released: the mapping and lock leaked and the volume stayed
// busy until the helper restarted. Now the publish and the release each
// take the session's volume lock, and whichever comes second knows about
// the first: a release before the publish marks the session, and attach,
// told so, releases the volume itself. The lock is never held across the
// slow part, so the exit path never waits on cryptsetup.

// volumeStore is what a session needs of the volume store (volumes; tests
// fake it).
type volumeStore interface {
	attach(f *os.File, req *helperapi.Volume, uid int, dmName string) (*attached, error)
	release(a *attached) error
}

// publishVol records a as the session's volume, which cleanup releases
// from then on. It reports false when the session has already released
// its volume (the VMM exited while attach was opening it): then the caller
// releases a itself.
func (sess *session) publishVol(a *attached) bool {
	sess.volMu.Lock()
	defer sess.volMu.Unlock()
	if sess.volReleased {
		return false
	}
	sess.vol = a
	return true
}

// takeVol marks the session's volume released and returns it, once: nil
// when the session has none, or has already released it.
func (sess *session) takeVol() *attached {
	sess.volMu.Lock()
	defer sess.volMu.Unlock()
	if sess.volReleased {
		return nil
	}
	sess.volReleased = true
	return sess.vol
}
