package hostd

// The R2 garbage collector, host side (hostd/r2/gc.go; #666, #580).
// DELETE /v1/r2/blob queues the blobs (r2.Deferred, kept in
// <data-dir>/r2-gc.queue across restarts) instead of deleting them: they
// go Config.R2GC.Grace later, so a get that read the index
// before an overwrite still finds the bytes it looked up. With the fs
// backend the host also sweeps its own disk every SweepEvery: blobs no
// bucket's index names any more (asked of mgmt, which answers only about
// the IDs this host holds) join the same queue.

import (
	"context"
	"path/filepath"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/r2"
)

func newR2GC(h *Host) *r2.Deferred {
	h.cfg.R2GC = h.cfg.R2GC.WithDefaults()
	return r2.NewDeferred(h.cfg.R2, h.cfg.R2GC.Grace, filepath.Join(h.cfg.DataDir, "r2-gc.queue"), h.log)
}

// startR2GC runs the deferred deletes and, with the fs backend, the sweep.
func (h *Host) startR2GC() {
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.r2gc.Run(h.ctx)
	}()
	fsb, ok := h.cfg.R2.(*r2.FS)
	if !ok || h.cfg.R2GC.SweepEvery < 0 {
		return
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		every := h.cfg.R2GC.SweepEvery
		for {
			t := time.NewTimer(every)
			select {
			case <-h.ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			h.r2Sweep(h.ctx, fsb)
		}
	}()
}

// r2Sweep sweeps the fs backend once.
func (h *Host) r2Sweep(ctx context.Context, fsb *r2.FS) r2.SweepStats {
	refs := func(ctx context.Context, tenant, workload, bucket string, ids []string) ([]string, error) {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return h.mgmt.R2ReferencedBlobs(cctx, tenant, workload, bucket, ids)
	}
	st := fsb.Sweep(ctx, time.Now(), h.cfg.R2GC.SweepMinAge, refs, h.r2gc.Delete, h.log)
	if st.Swept > 0 || st.Temp > 0 || st.Unsure > 0 {
		h.log.Info("r2 sweep", "buckets", st.Buckets, "asked", st.Old, "unreferenced", st.Swept, "partial_writes", st.Temp, "buckets_skipped", st.Unsure, "grace", h.cfg.R2GC.Grace)
	}
	return st
}
