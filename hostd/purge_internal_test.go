package hostd

import (
	"errors"
	"sync"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// TestPurgerConcurrent (#911): the heartbeat, the purges it starts, the
// assignment sync and the status all use the purger's books, from their
// own goroutines. Under -race, a method that skips purger.mu fails here.
// A finished purge is reported; a failed one is not, and starts again.
func TestPurgerConcurrent(t *testing.T) {
	t.Parallel()
	var p purger
	wp := mgmtapi.WorkloadPurge{TenantID: "tn", Workload: "gone"}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for range 200 {
				for _, id := range p.startTenantPurges([]string{"tn_gone"}) {
					p.endTenantPurge(id, nil)
				}
				for _, w := range p.startWorkloadPurges([]mgmtapi.WorkloadPurge{wp}) {
					p.endWorkloadPurge(w, errors.New("bucket down"))
				}
				p.purgedTenants()
				p.purgedWorkloads()
				p.setUnassigned(map[string]bool{"tn/gone": i%2 == 0})
				_ = p.unassigned()["tn/gone"]
			}
		})
	}
	wg.Wait()
	if got := p.purgedTenants(); len(got) != 1 || got[0] != "tn_gone" {
		t.Errorf("purged tenants: %v", got)
	}
	if got := p.purgedWorkloads(); len(got) != 0 {
		t.Errorf("a failed purge is reported: %v", got)
	}
	if got := p.startWorkloadPurges([]mgmtapi.WorkloadPurge{wp}); len(got) != 1 {
		t.Errorf("a failed purge doesn't start again: %v", got)
	}
}
