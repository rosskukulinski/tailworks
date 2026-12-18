package hostd

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// leaseKeeper keeps a claimed batch's leases alive in mgmt from the first
// claim until the batch is settled: through claimBatch's fill and the
// queue() run. Every vis/3 it extends all the leases it holds by vis.
//
// It starts when the first claim returns, not when queue() starts (#1141):
// a fill that ran longer than the visibility timeout (one slow pull on a
// loaded host) let the first messages become visible again, and a fill
// pull claimed them a second time, into the same batch, with an extra
// attempt. Lease semantics are unchanged; the leases are only extended
// sooner.
type leaseKeeper struct {
	mu     sync.Mutex
	leases []string
	stop   context.CancelFunc
	wg     sync.WaitGroup
}

// keepLeases starts extending batch's leases. ctx bounds it; Stop ends it.
func (h *Host) keepLeases(ctx context.Context, w *workload, k queueRunKey, batch []mgmtapi.QueueMessage, vis time.Duration) *leaseKeeper {
	ext, stop := context.WithCancel(ctx)
	lk := &leaseKeeper{stop: stop}
	lk.add(batch)
	lk.wg.Add(1)
	go func() {
		defer lk.wg.Done()
		defer h.recoverPanic(roleQueue, k.tenant, k.workload) // panicguard.go (#896)
		t := time.NewTicker(vis / 3)
		defer t.Stop()
		for {
			select {
			case <-ext.Done():
				return
			case <-t.C:
				a := mgmtapi.QueueAck{Extend: lk.held(), VisibilityTimeoutMs: vis.Milliseconds()}
				if _, err := h.mgmt.AckQueue(ext, k.tenant, k.queue, k.workload, w.epochNow(), a); err != nil && ext.Err() == nil {
					log := h.log
					if log == nil { // a bare Host{} in a unit test
						log = slog.Default()
					}
					log.Warn("queue lease extension failed", "workload", k.workload, "tenant", k.tenant, "queue", k.queue, "err", err)
				}
			}
		}
	}()
	return lk
}

// add keeps more's leases alive too (a fill pull's messages).
func (lk *leaseKeeper) add(more []mgmtapi.QueueMessage) {
	lk.mu.Lock()
	defer lk.mu.Unlock()
	for _, m := range more {
		lk.leases = append(lk.leases, m.LeaseID)
	}
}

func (lk *leaseKeeper) held() []string {
	lk.mu.Lock()
	defer lk.mu.Unlock()
	return append([]string(nil), lk.leases...)
}

// Stop ends the extensions and waits for an extension in flight, so the
// settle that follows isn't raced by one.
func (lk *leaseKeeper) Stop() {
	if lk == nil {
		return
	}
	lk.stop()
	lk.wg.Wait()
}
