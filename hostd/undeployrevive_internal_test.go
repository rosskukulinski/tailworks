package hostd

import "testing"

// TestRedeployForgetsUndeployTombstones (#577): an undeploy and a deploy
// again between two syncs leave the workload assigned throughout, so the
// unassigned sweep never runs. Once deploy has created the entry node
// again (mgmt released every name of the workload), the workload's other
// tombstones go and their names can be admitted again. Without a killed
// entry node (a plain redeploy after `tw kill`) they stay.
func TestRedeployForgetsUndeployTombstones(t *testing.T) {
	t.Parallel()
	h, inst, _ := admitKillHost(t)
	w := inst.w
	room := liveObject(h, "obj_r", "Room", "r")
	if err := h.killLocal(room.ID, "tw kill"); err != nil {
		t.Fatal(err)
	}
	admit := func() (int, map[string]any) {
		return platformCall(t, h, inst, "admit", map[string]any{"class": "Room", "name": "r", "as": map[string]any{"class": "Room", "name": "parent"}})
	}
	// A redeploy while the workload stays deployed: the kill stands.
	wasKilled := h.entryKilled(w)
	h.forgetRevivedTombstones(w, wasKilled)
	if code, r := admit(); wasKilled || code != 410 || r["code"] != "killed" {
		t.Fatalf("redeploy without undeploy: entry killed %v, admit %d %v (want false, 410 killed)", wasKilled, code, r)
	}
	// Undeploy: the entry node is killed too, then the deploy again.
	entry := liveObject(h, "obj_app", "", "app")
	if err := h.killLocal(entry.ID, "undeployed"); err != nil {
		t.Fatal(err)
	}
	if !h.entryKilled(w) {
		t.Fatal("entry node not seen as killed")
	}
	h.forgetRevivedTombstones(w, true)
	h.mu.Lock()
	n := len(h.objects)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d tombstones kept after the workload was deployed again", n)
	}
	if code, r := admit(); code != 200 || r["existing"] != false {
		t.Fatalf("admit after the deploy again: %d %v (want 200, a new name)", code, r)
	}
}
