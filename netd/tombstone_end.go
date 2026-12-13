package netd

import (
	"os"
	"sync"
	"time"
)

// A kill with KillOptions.Tombstone keeps the killed node up for a while
// (answering object_killed), then closes it and removes its state dir.
// Object IDs are deterministic, so the same ID can be created again before
// that (issue #364: a workload deployed again right after `tw undeploy`,
// once mgmt has forgotten the killed objects). The new node uses the same
// state dir, so the tombstone must end first: otherwise the old node keeps
// running on that dir and, when its timer fires, removes the new node's
// state. Create ends it early; the timer then does nothing.
//
// A kill with KillOptions.Linger ends the same way. hostd's fence lingers
// with KeepState (#1101), and its node rejoins from that dir when the
// workload comes back here, possibly while the old node is still up.

// tombstoneEnd ends one kill's tombstone, once (zero value: no tombstone).
type tombstoneEnd struct {
	mu    sync.Mutex
	end   func()
	timer *time.Timer
}

// arm schedules the end of o's tombstone after d: close the node and, unless
// keep, remove its state dir.
func (t *tombstoneEnd) arm(o *Object, keep bool, d time.Duration) {
	var once sync.Once
	end := func() {
		once.Do(func() {
			o.teardown()
			if !keep {
				os.RemoveAll(o.dir)
			}
		})
	}
	t.mu.Lock()
	t.end = end
	t.timer = time.AfterFunc(d, end)
	t.mu.Unlock()
}

// now ends the tombstone at once if one is up; a no-op otherwise. It
// returns once the node is closed, also when another caller (or the timer)
// is closing it already: end stays set and runs once, so a second caller
// waits for the first. hostd ends a linger outside its lock, and Create's
// end under it is the backstop (#1111): had that one returned at once, the
// new node would start on the dir the old one still ran on.
func (t *tombstoneEnd) now() {
	t.mu.Lock()
	end, timer := t.end, t.timer
	t.timer = nil
	t.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if end != nil {
		end()
	}
}

// endTombstoneOf ends the tombstone of the killed object id, if it is still
// up, so a new object of the same ID can take its state dir.
func (r *Registry) endTombstoneOf(id string) {
	if o := r.Get(id); o != nil && o.State() == StateKilled {
		o.tomb.now()
	}
}

// EndLinger closes the node of the killed object id now, if a Linger (or a
// Tombstone) still keeps it up, and returns once it is closed. Create does
// the same, but its caller may hold a lock that a node's close (~200 ms)
// should not be held under: hostd calls this first (#1101).
func (r *Registry) EndLinger(id string) { r.endTombstoneOf(id) }
