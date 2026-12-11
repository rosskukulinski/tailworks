package mgmt

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestLeaseSince (#565, #577), on SQLite and Postgres: a lease's Since is
// the epoch at which it came to its holder from another host. A renew, a
// re-acquire by the same holder (after expiry or a release: an undeploy
// and a deploy again on the same host) and a move to itself keep it; a
// takeover or a move to another host starts a new run at the new epoch,
// including a move back to a host that held it before.
func TestLeaseSince(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		name := LeaseName(fmt.Sprintf("tn_ls%d", time.Now().UnixNano()%1e9), "w")
		now := time.UnixMilli(5_000_000)
		ttl := time.Minute
		want := func(step string, l Lease, err error, holder string, epoch, since int64) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", step, err)
			}
			if l.Holder != holder || l.Epoch != epoch || l.Since != since {
				t.Fatalf("%s: holder %q epoch %d since %d, want %q %d %d", step, l.Holder, l.Epoch, l.Since, holder, epoch, since)
			}
			g, err := s.GetLease(ctx, name)
			if err != nil || g.Since != since || g.Epoch != epoch {
				t.Fatalf("%s: GetLease %+v %v, want epoch %d since %d", step, g, err, epoch, since)
			}
		}
		l, err := s.AcquireLease(ctx, name, "h1", ttl, now)
		want("first acquire", l, err, "h1", 1, 1)
		l, err = s.RenewLease(ctx, name, "h1", 1, ttl, now)
		want("renew", l, err, "h1", 1, 1)
		l, err = s.AcquireLease(ctx, name, "h1", ttl, now)
		want("re-acquire by the holder", l, err, "h1", 2, 1)
		if err := s.ReleaseLease(ctx, name, "h1", 2); err != nil {
			t.Fatal(err)
		}
		l, err = s.AcquireLease(ctx, name, "h1", ttl, now)
		want("acquire after release, same host (redeploy after undeploy)", l, err, "h1", 3, 1)
		l, err = s.MoveLease(ctx, name, "h1", 3, "h1", ttl, now)
		want("move to itself", l, err, "h1", 4, 1)
		l, err = s.MoveLease(ctx, name, "h1", 4, "h2", ttl, now)
		want("move to h2", l, err, "h2", 5, 5)
		l, err = s.AcquireLease(ctx, name, "h1", ttl, now.Add(2*ttl))
		want("takeover of the expired lease by h1 (a move back)", l, err, "h1", 6, 6)
		if err := s.ReleaseLease(ctx, name, "h1", 6); err != nil {
			t.Fatal(err)
		}
		l, err = s.AcquireLease(ctx, name, "h2", ttl, now)
		want("acquire after release, another host", l, err, "h2", 7, 7)
		l, err = s.MoveLease(ctx, name, "h2", 7, "h1", ttl, now)
		want("move back to h1", l, err, "h1", 8, 8)
	})
}
