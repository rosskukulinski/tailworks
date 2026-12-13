package multimgmt

// The I3 oracle's key accounting. This file has no build tag, so `make test`
// runs its unit test; the e2emultimgmt scenarios (chaos_test.go) call it.

import (
	"fmt"
	"sort"
	"testing"
	"time"
)

// mmKey is one key the fake Tailscale API created for an object and that is
// still live (not deleted).
type mmKey struct {
	ID      string
	Object  string
	Replica int // the replica whose CreateKey made it; -1 when unknown
	Created time.Time
}

// mmI3KillBefore and mmI3KillAfter bound the SIGKILL window I3 tolerates an
// orphan key in: created at most mmI3KillBefore before a SIGKILL of the
// replica that created it, or up to mmI3KillAfter after the signal was sent
// (the CreateKey request may reach the fake API just after it).
const (
	mmI3KillBefore = time.Second
	mmI3KillAfter  = 100 * time.Millisecond
)

// mmI3Check applies I3 (at most one undeleted key per object) to the live
// keys and returns the objects that break it ("object:live keys") and the
// keys it tolerated.
//
// It tolerates one known gap (#776): a replica SIGKILLed between CreateKey
// and the commit never gets to undo its key, and after the restart another
// attempt mints the object's real key. Only the mint claimant calls
// CreateKey, so the replica that created a key is the one that held the
// claim. A key is tolerated only when all of these hold:
//   - it was never committed to an object and no credential was released
//     for it (referenced has neither: objects.key_id, mint and credential
//     audit records);
//   - its creating replica was SIGKILLed within mmI3KillBefore after the
//     create (kills: SIGKILL times per replica).
//
// Everything else stays strict. The tolerated orphan is a real, if minor,
// leak in production: a single-use, preauthorized, tagged key whose secret
// never left the dead process (and, at most, an unreferenced custody
// entry). Nothing deletes it; it expires at the API within KeyExpiry
// (5 min).
//
// Not tolerated, by design: a key whose commit outcome mgmt could not read
// back (#1053, mgmt/mintundo.go). It stays live, with its custody entry,
// until a reconcile on a fresh context reads the object: kept when the
// object holds it, else deleted. That takes seconds once the store answers
// again, well inside the quiescence this check follows, so a second live
// key here is a reconcile still running, which the replica's log shows as
// "mint outcome unknown; reconciling" without its "mint outcome
// reconciled". The custody half of I3 (every minted object's credential is
// releasable) is what #1053 broke: an unknown outcome was undone, and the
// landed commit's object kept a key without its custody entry.
func mmI3Check(live []mmKey, referenced map[string]bool, kills map[int][]time.Time) (dup, tolerated []string) {
	byObject := map[string][]mmKey{}
	for _, k := range live {
		byObject[k.Object] = append(byObject[k.Object], k)
	}
	for obj, keys := range byObject {
		if len(keys) < 2 {
			continue
		}
		strict := 0
		var tol []string
		for _, k := range keys {
			if mmI3Orphan(k, referenced, kills) {
				tol = append(tol, k.ID)
			} else {
				strict++
			}
		}
		if strict > 1 {
			dup = append(dup, fmt.Sprintf("%s:%d", obj, len(keys)))
			continue
		}
		tolerated = append(tolerated, tol...)
	}
	sort.Strings(dup)
	sort.Strings(tolerated)
	return dup, tolerated
}

// mmI3Orphan reports whether k is a SIGKILL orphan mmI3Check tolerates.
func mmI3Orphan(k mmKey, referenced map[string]bool, kills map[int][]time.Time) bool {
	if referenced[k.ID] || k.Replica < 0 {
		return false
	}
	for _, kt := range kills[k.Replica] {
		if !k.Created.Before(kt.Add(-mmI3KillBefore)) && !k.Created.After(kt.Add(mmI3KillAfter)) {
			return true
		}
	}
	return false
}

// TestMMI3Check: I3 tolerates an extra key only as a SIGKILL orphan of the
// replica that created it; every other extra live key is still flagged.
func TestMMI3Check(t *testing.T) {
	kill := time.Date(2026, 12, 10, 20, 16, 58, 777e6, time.UTC)
	kills := map[int][]time.Time{0: {kill}}
	committed := mmKey{ID: "k000367", Object: "o1", Replica: 1, Created: kill.Add(2 * time.Second)}
	referenced := map[string]bool{committed.ID: true}
	for _, tc := range []struct {
		name    string
		extra   mmKey
		ref     bool
		wantDup bool
	}{
		{"orphan of the killed claimant", mmKey{ID: "k000366", Object: "o1", Replica: 0, Created: kill.Add(-100 * time.Millisecond)}, false, false},
		{"created too long before the kill", mmKey{ID: "k000366", Object: "o1", Replica: 0, Created: kill.Add(-3 * time.Second)}, false, true},
		{"created by a replica that wasn't killed", mmKey{ID: "k000366", Object: "o1", Replica: 2, Created: kill.Add(-100 * time.Millisecond)}, false, true},
		{"creator unknown", mmKey{ID: "k000366", Object: "o1", Replica: -1, Created: kill.Add(-100 * time.Millisecond)}, false, true},
		{"committed or released", mmKey{ID: "k000366", Object: "o1", Replica: 0, Created: kill.Add(-100 * time.Millisecond)}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := map[string]bool{}
			for k := range referenced {
				ref[k] = true
			}
			ref[tc.extra.ID] = tc.ref
			dup, tol := mmI3Check([]mmKey{committed, tc.extra}, ref, kills)
			if got := len(dup) > 0; got != tc.wantDup {
				t.Fatalf("dup=%v tolerated=%v, want flagged=%v", dup, tol, tc.wantDup)
			}
			if !tc.wantDup && (len(tol) != 1 || tol[0] != tc.extra.ID) {
				t.Fatalf("tolerated=%v, want [%s]", tol, tc.extra.ID)
			}
		})
	}
}
