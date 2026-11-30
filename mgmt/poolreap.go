package mgmt

import "time"

// poolJoinDeadline is how long a pool node (ADR-031) may stay pending or
// minted before the reaper kills it. A join takes seconds; a pool node
// still unjoined after this was orphaned by its host, most likely by a
// crash between mgmt's create and hostd saving the object (#610). Its name
// has a random suffix, so nothing ever asks for it again, and without the
// reaper it would hold a minted key in custody and count against the
// tenant's maxObjects forever.
const poolJoinDeadline = 10 * time.Minute

// poolReapReason is the reaper's reason to kill o, a live object: an
// unjoined pool node past poolJoinDeadline, or "" for anything else. The
// kill revokes its unused key and wipes the custody copy, as for any
// object killed before it joined.
func poolReapReason(o Object, nowMS int64) string {
	if o.Namespace != PoolNamespace || (o.Status != StatusPending && o.Status != StatusMinted) {
		return ""
	}
	if nowMS < o.CreatedAt+poolJoinDeadline.Milliseconds() {
		return ""
	}
	return "pool_unjoined"
}
