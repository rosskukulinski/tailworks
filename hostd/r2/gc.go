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
	"os"
	"strconv"
	"strings"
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
// waits the same Grace). With a path, the queue is also a file there (one
// "<due unix ms> <name>" line per delete, appended as it is queued and
// rewritten as it drains), so a tw-hostd restart picks up where it left
// off instead of leaving the queued blobs behind; on s3 nothing else would
// ever delete them.
type Deferred struct {
	be    Backend
	grace time.Duration
	log   *slog.Logger
	path  string

	mu      sync.Mutex
	q       []deferredDel
	wake    chan struct{}
	dropped int
	f       *os.File // the queue file, open for appends (nil: none)
	done    int      // entries off the queue since the file was rewritten
}

type deferredDel struct {
	name  string
	due   time.Time
	tries int
}

// compactEvery: the queue file is rewritten once this many entries have
// left the queue (and they outnumber those still in it).
const compactEvery = 4096

// NewDeferred returns a queue deleting from be, grace after each Delete,
// kept in the file path ("": in memory only). The deletes a previous
// queue at path still held are queued again, with their due times.
func NewDeferred(be Backend, grace time.Duration, path string, log *slog.Logger) *Deferred {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	d := &Deferred{be: be, grace: grace, log: log, path: path, wake: make(chan struct{}, 1)}
	if path == "" {
		return d
	}
	if b, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			ms, name, ok := strings.Cut(l, " ")
			n, err := strconv.ParseInt(ms, 10, 64)
			if !ok || err != nil || name == "" || len(d.q) >= maxDeferred {
				continue // a torn last line
			}
			d.q = append(d.q, deferredDel{name: name, due: time.UnixMilli(n)})
		}
		if len(d.q) > 0 {
			log.Info("r2: resuming deferred blob deletes", "queued", len(d.q))
		}
	}
	d.mu.Lock()
	d.rewriteLocked()
	d.mu.Unlock()
	return d
}

// rewriteLocked writes the queue file anew from q and reopens it for
// appends. Any failure leaves the queue in memory only.
func (d *Deferred) rewriteLocked() {
	if d.f != nil {
		d.f.Close()
		d.f = nil
	}
	d.done = 0
	var b strings.Builder
	for _, e := range d.q {
		b.WriteString(deferredLine(e))
	}
	tmp := d.path + ".tmp"
	err := os.WriteFile(tmp, []byte(b.String()), 0o600)
	if err == nil {
		err = os.Rename(tmp, d.path)
	}
	if err == nil {
		d.f, err = os.OpenFile(d.path, os.O_WRONLY|os.O_APPEND, 0o600)
	}
	if err != nil {
		d.log.Warn("r2: deferred blob deletes are kept in memory only (a restart leaves them in the backend)", "file", d.path, "err", err)
	}
}

func deferredLine(e deferredDel) string {
	return strconv.FormatInt(e.due.UnixMilli(), 10) + " " + e.name + "\n"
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
	if d.f != nil {
		if _, err := d.f.WriteString(deferredLine(e)); err != nil {
			d.log.Warn("r2: deferred blob delete not written to its file", "file", d.path, "err", err)
		}
	}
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
		if ctx.Err() != nil {
			d.stop()
			return
		}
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
				if d.done++; d.f != nil && d.done >= compactEvery && d.done > len(d.q) {
					d.rewriteLocked()
				}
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
			d.stop()
			return
		case <-wait:
		case <-d.wake:
			if t != nil {
				t.Stop()
			}
		}
	}
}

// stop writes what is left to the queue file, for the next start.
func (d *Deferred) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.f != nil {
		d.rewriteLocked()
		d.f.Close()
		d.f = nil
	}
}

func (d *Deferred) del(ctx context.Context, e deferredDel) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	err := d.be.Delete(cctx, e.name)
	cancel()
	if err == nil {
		return
	}
	if ctx.Err() != nil {
		// Stopping: keep it (first, as it was) for the next start.
		d.mu.Lock()
		d.q = append([]deferredDel{e}, d.q...)
		d.mu.Unlock()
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
