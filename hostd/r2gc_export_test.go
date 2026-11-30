package hostd

import (
	"context"

	"github.com/rosskukulinski/tailworks/hostd/r2"
)

// R2SweepNow sweeps the fs backend once (as the sweep loop does every
// Config.R2GC.SweepEvery) and returns how many blobs it queued.
func (h *Host) R2SweepNow(ctx context.Context) r2.SweepStats {
	return h.r2Sweep(ctx, h.cfg.R2.(*r2.FS))
}
