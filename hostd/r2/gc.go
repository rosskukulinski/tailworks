package r2

// The garbage collector's two halves (#666, #580):
//
//   - Deferred: a blob the index stopped naming (overwritten, deleted,
//     an aborted upload's part) is deleted Grace after the platform asks,
//     not at once. A get reads the index, then opens the blob it named;
//     another put (on this host or a replica's) can supersede that blob
//     in between. Holding the delete for longer than any get takes from
//     its index read to opening its blobs means a get always finds the
//     blob it read, however slow the backend (#666).
//   - FS.Sweep (sweep.go): with the fs backend, a host's blobs that no
//     bucket index names any more (left on a host the workload moved
//     away from, by a crash, or by a lost delete) are found and handed to
//     Deferred (#580).

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Defaults of GCOptions.
const (
	// DefaultGrace is how long a superseded blob is kept: far longer than
	// a get's index read to blob open (an S3 call waits at most 60 s for
	// its answer, a journal read 10 s).
	DefaultGrace = 10 * time.Minute
	// DefaultSweepEvery is how often the fs backend is swept.
	DefaultSweepEvery = time.Hour
	// DefaultSweepMinAge: a blob younger than this is never swept. A put
	// writes its blob before the index row that names it, so a new blob is
	// unreferenced until that append lands (seconds, at most mgmt's 30 s
	// timeout).
	DefaultSweepMinAge = time.Hour
)

// GCOptions tunes the garbage collector (tw-hostd -r2-gc-grace,
// -r2-sweep-every, -r2-sweep-min-age). Zero values are the defaults.
type GCOptions struct {
	Grace       time.Duration
	SweepEvery  time.Duration // < 0: never sweep
	SweepMinAge time.Duration
}

// WithDefaults fills the zero fields.
func (o GCOptions) WithDefaults() GCOptions {
	if o.Grace <= 0 {
		o.Grace = DefaultGrace
	}
	if o.SweepEvery == 0 {
		o.SweepEvery = DefaultSweepEvery
	}
	if o.SweepMinAge <= 0 {
		o.SweepMinAge = DefaultSweepMinAge
	}
	return o
}

// maxDeferred bounds the queue (about 100 bytes an entry). Past it a
// delete is dropped, not done early: an orphan is wasted space (the fs
// sweep finds it), an early delete breaks a get.
const maxDeferred = 1 << 20

// deferredTries is how often a failing delete is tried (Grace apart).
const deferredTries = 3

// Deferred deletes blobs Grace after Delete is called (FIFO: every entry
// waits the same Grace). The queue is in memory: blobs queued when
// tw-hostd stops stay in the backend (the fs sweep finds them later).
type Deferred struct {
	be    Backend
	grace time.Duration
	log   *slog.Logger

	mu      sync.Mutex
	q       []deferredDel
	wake    chan struct{}
	dropped int
}

type deferredDel struct {
	name  string
	due   time.Time
	tries int
}

// NewDeferred returns a queue deleting from be, grace after each Delete.
func NewDeferred(be Backend, grace time.Duration, log *slog.Logger) *Deferred {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Deferred{be: be, grace: grace, log: log, wake: make(chan struct{}, 1)}
}

// Grace is how long a blob waits.
func (d *Deferred) Grace() time.Duration { return d.grace }

// Delete queues name for deletion after the grace.
func (d *Deferred) Delete(name string) {
	d.push(deferredDel{name: name, due: time.Now().Add(d.grace)})
}

func (d *Deferred) push(e deferredDel) {
	d.mu.Lock()
	if len(d.q) >= maxDeferred {
		d.dropped++
		n := d.dropped
		d.mu.Unlock()
		if n == 1 || n%10000 == 0 {
			d.log.Warn("r2: deferred blob deletes are full; leaving blobs in the backend", "queued", maxDeferred, "dropped", n)
		}
		return
	}
	d.q = append(d.q, e)
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Pending is how many deletes wait.
func (d *Deferred) Pending() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.q)
}

// Run deletes due blobs until ctx is done.
func (d *Deferred) Run(ctx context.Context) {
	for {
		d.mu.Lock()
		var wait <-chan time.Time
		var t *time.Timer
		if len(d.q) > 0 {
			if dt := time.Until(d.q[0].due); dt > 0 {
				t = time.NewTimer(dt)
				wait = t.C
			} else {
				e := d.q[0]
				d.q[0] = deferredDel{}
				d.q = d.q[1:]
				d.mu.Unlock()
				d.del(ctx, e)
				continue
			}
		}
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return
		case <-wait:
		case <-d.wake:
			if t != nil {
				t.Stop()
			}
		}
	}
}

func (d *Deferred) del(ctx context.Context, e deferredDel) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	err := d.be.Delete(cctx, e.name)
	cancel()
	if err == nil || ctx.Err() != nil {
		return
	}
	e.tries++
	if e.tries >= deferredTries {
		d.log.Warn("r2: blob delete failed; leaving it in the backend", "blob", e.name, "tries", e.tries, "err", err)
		return
	}
	d.log.Info("r2: blob delete failed; trying again later", "blob", e.name, "err", err)
	e.due = time.Now().Add(d.grace)
	d.push(e)
}
