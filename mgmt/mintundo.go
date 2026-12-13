package mgmt

import (
	"context"
	"errors"
	"time"
)

// A mint commit (the UpdateObject to minted) that returns an error has
// either landed, when the context ran out during COMMIT (the object holds
// the attempt's key, which must stay), or not (the attempt's key and its
// custody entry must go). Telling which takes a read of the object, and a
// store slow enough to fail the commit can fail that read too (#1053). The
// outcome is then unknown, and the attempt is settled once the store
// answers again, on a context of its own, rather than undone: an undo on a
// commit that had landed deleted the object's own key and credential (the
// object stayed minted, every release answered custody: not found). Only
// the object's KeyID decides. Keyed custody names make an undo touch
// nothing but the attempt's own entry.

// mintReadBackoff is the first pause between two reads of the object when
// one fails fast (a dropped connection, a lock timeout); it doubles. A
// read that spends the whole budget gets no retry.
const mintReadBackoff = 250 * time.Millisecond

// A reconcile reads the object again after mintReconcileBackoff, doubling
// up to mintReconcileMaxBackoff, at most mintReconcileAttempts times: about
// two minutes when every read times out (TestTimingRelations keeps that
// under KeyExpiry). Then it gives up and logs the IDs at error: the key is
// single-use and expires at the API within KeyExpiry; a custody entry may
// be left behind.
const (
	mintReconcileAttempts   = 10
	mintReconcileBackoff    = time.Second
	mintReconcileMaxBackoff = 8 * time.Second
)

// mintLanded reports whether a mint commit that returned an error landed
// anyway: the object then holds keyID, and undoing the attempt would delete
// the object's own key. It reads on a context of its own, as the attempt's
// may be done (#776), retrying within mintFinishTimeout. known is false
// when no read answered in time: the caller must then neither keep nor
// undo, but reconcileMint.
func (m *Mgmt) mintLanded(ctx context.Context, id, keyID string) (landed, known bool) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mintFinishTimeout)
	defer cancel()
	return m.readMintOutcome(rctx, id, keyID)
}

// readMintOutcome reads the object until ctx runs out. An object that is
// gone holds no key: known, and not landed.
func (m *Mgmt) readMintOutcome(ctx context.Context, id, keyID string) (landed, known bool) {
	for backoff := mintReadBackoff; ; backoff *= 2 {
		o, err := m.store.GetObject(ctx, id)
		switch {
		case err == nil:
			return o.KeyID == keyID, true
		case errors.Is(err, ErrNotFound):
			return false, true
		}
		select {
		case <-ctx.Done():
			return false, false
		case <-m.clock.After(backoff):
		}
	}
}

// mintAttempt is a mint whose commit returned an error and whose outcome
// the store could not tell within the mint's budget.
type mintAttempt struct {
	tenant, object, keyID, custody string
	// undo deletes what the attempt created: its key (or the pool key it
	// took) and its own custody entry. kept finishes an attempt whose
	// commit turns out to have landed (nil: nothing to finish). Each runs
	// on a context of its own.
	undo, kept func()
}

// reconcileMint settles a later: its key and custody entry stay until a
// read of the object answers, then the attempt is kept (the object holds
// its key) or undone (anything else). cause is the commit's error. Close
// waits for the reconcile; on shutdown it reads once more and stops.
func (m *Mgmt) reconcileMint(a mintAttempt, cause error) {
	m.log.Warn("mint outcome unknown; reconciling", "object", a.object, "tenant", a.tenant, "keyID", a.keyID, "err", cause)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.settleMint(a)
	}()
}

func (m *Mgmt) settleMint(a mintAttempt) {
	backoff := mintReconcileBackoff
	for attempt := 1; attempt <= mintReconcileAttempts; attempt++ {
		closing := false
		select {
		case <-m.ctx.Done():
			closing = true
		case <-m.clock.After(backoff):
		}
		rctx, cancel := context.WithTimeout(context.Background(), mintFinishTimeout)
		landed, known := m.readMintOutcome(rctx, a.object, a.keyID)
		cancel()
		if known {
			outcome := "undone"
			if landed {
				outcome = "kept"
				if a.kept != nil {
					a.kept()
				}
				m.notify(a.object) // credential waiters on this replica
			} else {
				a.undo()
			}
			sli.mintUnknown.Add(1, outcome) // metrics_sli.go
			m.log.Info("mint outcome reconciled", "object", a.object, "keyID", a.keyID, "outcome", outcome, "attempt", attempt)
			return
		}
		if closing {
			break
		}
		backoff = min(2*backoff, mintReconcileMaxBackoff)
	}
	sli.mintUnknown.Add(1, "unresolved")
	m.log.Error("mint outcome unresolved; key and custody entry left (the key expires at the API)",
		"object", a.object, "tenant", a.tenant, "keyID", a.keyID, "custody", a.custody)
}

// adoptAttempt is adoptWarmKey's attempt to make pool key wk object o's
// (own is the object's custody entry for it). Undone, that entry goes and
// the key is revoked with its pool row; kept, only the pool's copies go,
// as on the adopt's own success path.
func (m *Mgmt) adoptAttempt(t Tenant, o Object, wk WarmKey, own string) mintAttempt {
	fresh := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), mintFinishTimeout)
	}
	return mintAttempt{tenant: t.ID, object: o.ID, keyID: wk.KeyID, custody: own,
		undo: func() {
			ctx, cancel := fresh()
			defer cancel()
			m.custody.Delete(ctx, own)
			m.log.Warn("warm key discarded", "tenant", t.ID, "keyID", wk.KeyID, "object", o.ID, "why", "mint did not land")
			m.revokeWarm(ctx, t, wk)
		},
		kept: func() {
			ctx, cancel := fresh()
			defer cancel()
			m.custody.Delete(ctx, poolCustodyName(t.ID, wk.KeyID))
			if ws := m.warmStore(); ws != nil {
				ws.DeleteWarmKey(ctx, wk.TenantID, wk.KeyID)
			}
		}}
}
