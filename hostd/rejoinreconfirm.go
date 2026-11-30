package hostd

// Re-confirming a workload's other non-live objects with mgmt when a deploy
// rejoins them (#684).
//
// ensure re-confirms a non-live object before it restarts its node
// (objectreconfirm.go, #593), but a deploy also rejoins the workload's
// other saved objects (its Durable Object class nodes) from their saved
// state, without ensure. After an undeploy mgmt purged those objects too,
// so on a host the workload had moved away from, a rejoined node's ready
// report got not_found, and the next ensure found the node live and never
// asked. So the rejoin goes through the same re-confirm, with the same
// bound (once per object per deployment) and the same fail-static
// fallback (mgmt unreachable or failing: the node restarts from local
// state). Pool nodes have no identity of their own to re-confirm and
// rejoin as before.

// rejoinReconfirmPar bounds the re-confirm calls a rejoin has in flight,
// so a host with many saved objects doesn't flood mgmt when it starts.
const rejoinReconfirmPar = 8

// rejoinJob is a saved object a rejoin re-confirms with mgmt before its
// node starts.
type rejoinJob struct {
	c   *createCall
	key string
	o   *object
}

// rejoinLocked starts o's node, or appends the re-confirm o is due first.
// An ensure in flight for o's identity decides for it. h.mu must be held.
func (h *Host) rejoinLocked(w *workload, o *object, jobs []rejoinJob) []rejoinJob {
	key := o.key()
	if !o.isPool() && h.byKey[key] == o {
		if h.creating[key] != nil {
			return jobs
		}
		if c := h.reconfirmDueLocked(w, o, key); c != nil {
			return append(jobs, rejoinJob{c: c, key: key, o: o})
		}
	}
	h.startNodeLocked(o)
	return jobs
}

// rejoinReconfirm runs the re-confirms of a rejoin, rejoinReconfirmPar at
// a time. Each one starts the object's node, replaces it with mgmt's new
// object, or leaves it stopped on mgmt's refusal (reconfirm).
func (h *Host) rejoinReconfirm(w *workload, jobs []rejoinJob) {
	sem := make(chan struct{}, rejoinReconfirmPar)
	for _, j := range jobs {
		sem <- struct{}{}
		go func() {
			defer func() { <-sem }()
			var parent *object
			if j.o.Parent != "" {
				// A spawn: mgmt checks the delegation by the parent's ID.
				parent = &object{ID: j.o.Parent, ActingFor: j.o.ActingFor}
			}
			if _, err := h.reconfirm(h.ctx, j.c, j.key, w, j.o, j.o.Class, j.o.Name, parent, nil, "", j.o.ActingFor); err != nil {
				h.log.Warn("saved object not rejoined: mgmt refused it", "object", j.o.ID, "class", j.o.Class, "name", j.o.Name, "err", err)
			}
		}()
	}
}
