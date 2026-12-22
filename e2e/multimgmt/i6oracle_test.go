//go:build e2emultimgmt

package multimgmt

import (
	"database/sql"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// i6ReapInterval is the harness's -reap-interval (harness_test.go): how
// often each replica sweeps due device deletes.
const i6ReapInterval = 2 * time.Second

// i6LeftDevices returns the stable node IDs of killed objects whose device
// the fake control plane never saw deleted.
//
// A replica SIGKILLed after claiming a device delete and before running it
// holds that claim for mgmt.DeviceDeleteClaimTTL; only then can another
// replica's sweep run it (F20). That's by design, so when devices are
// left, I6 waits until the claim of the last SIGKILL has lapsed and two
// sweeps have run before it fails (#1159, S7a). A delete that never
// happens still fails; a clean run doesn't wait.
func i6LeftDevices(db *sql.DB, c *cluster, tenantID string) (left []string, waited time.Duration) {
	var lastKill time.Time
	for _, ts := range c.killTimes() {
		for _, t := range ts {
			if t.After(lastKill) {
				lastKill = t
			}
		}
	}
	deadline := lastKill.Add(mgmt.DeviceDeleteClaimTTL + 2*i6ReapInterval)
	start := time.Now()
	for {
		left = i6Left(db, c, tenantID)
		if len(left) == 0 || !time.Now().Before(deadline) {
			return left, time.Since(start).Round(time.Second)
		}
		time.Sleep(time.Second)
	}
}

func i6Left(db *sql.DB, c *cluster, tenantID string) []string {
	rows, err := db.Query("SELECT stable_node_id FROM objects WHERE tenant_id=$1 AND status='killed' AND stable_node_id<>''", tenantID)
	if err != nil {
		return []string{"query: " + err.Error()}
	}
	defer rows.Close()
	c.ts.mu.Lock()
	deleted := map[string]bool{}
	for _, d := range c.ts.deletedDevs {
		deleted[d] = true
	}
	c.ts.mu.Unlock()
	var left []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		if !deleted[n] {
			left = append(left, n)
		}
	}
	return left
}
