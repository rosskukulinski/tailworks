package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/tailscale/hujson"
)

// Removal: the one non-additive policy write tailworks makes (issue #850,
// the reviewed exception to RT-06). Forgetting a workload removes the
// entries tailworks wrote for it that nothing else needs. Which entries
// those are is mgmt's decision (mgmt/forgetpolicy.go); this file makes
// sure the write does that and nothing more:
//
//   - Check: every entry to remove is one tailworks could have added (a
//     snippet Check admits). An operator's own group, user, ACL or
//     non-tailworks tag can never be named for removal.
//   - Never anything of tailworks' own infrastructure: tagOwners of tag:tw,
//     tag:tw-mgmt or tag:tw-host, or a grant or nodeAttrs entry naming
//     tag:tw-mgmt or tag:tw-host (InfraTags).
//   - Exact match only. A grant or nodeAttrs entry goes only when one in
//     the policy is equal to it (normalized JSON); one occurrence per entry
//     named. A tagOwners or autoApprovers.services key goes only whole, and
//     only when every value it has is one the removal names: a key the
//     operator defined, or added an owner to, stays. Nothing is ever
//     edited in place.
//   - A tagOwners key still referenced anywhere else in the resulting
//     policy (a grant, ACL, test, another key's owners, an approver) stays:
//     the control plane rejects a policy that uses an undefined tag.
//   - VerifyRemovalOnly recomputes the result against the policy as read:
//     every other top-level key is unchanged, and each section is the old
//     one with exactly the removed entries gone, in the same order.
//   - Read with an ETag, validate, write with If-Match (RemoveRetry).

// InfraTags are tailworks' own infrastructure tags (InfraSnippet). A
// removal never touches their tagOwners entries, nor a grant or nodeAttrs
// entry naming tag:tw-mgmt or tag:tw-host.
var InfraTags = []string{"tag:tw", "tag:tw-host", "tag:tw-mgmt"}

// RemoveResult reports what Remove did.
type RemoveResult struct {
	// Removed are the entries removed (Changed) or that would have been.
	Removed Snippet
	// Kept are tagOwners keys named for removal that stay because the rest
	// of the policy still uses them.
	Kept    []string
	Changed bool
	OldETag string
	NewETag string
	Before  []byte
}

// checkRemoval refuses a removal that names anything tailworks would not
// have added, or any of its infrastructure entries.
func checkRemoval(r Snippet, o Options) error {
	if err := Check(r, o); err != nil {
		return fmt.Errorf("policy removal: %w", err)
	}
	for t := range r.TagOwners {
		if slices.Contains(InfraTags, t) {
			return fmt.Errorf("policy removal: refusing to remove tagOwners %q: tailworks' own infrastructure tag", t)
		}
	}
	infra := func(kind string, i int, e map[string]any, keys ...string) error {
		for _, k := range keys {
			for _, v := range strs(e[k]) {
				if v == "tag:tw-mgmt" || v == "tag:tw-host" {
					return fmt.Errorf("policy removal: refusing to remove %s %d: it names %s, tailworks' own infrastructure", kind, i, v)
				}
			}
		}
		return nil
	}
	for i, g := range r.Grants {
		if err := infra("grant", i, g, "src", "dst"); err != nil {
			return err
		}
	}
	for i, n := range r.NodeAttrs {
		if err := infra("nodeAttrs", i, n, "target"); err != nil {
			return err
		}
	}
	return nil
}

// RemoveWith returns policy with the entries of r that it holds removed,
// what was removed, and the tagOwners keys kept because the rest of the
// policy still references them. It refuses removals checkRemoval rejects
// and any result VerifyRemovalOnly does not confirm. Comments elsewhere in
// the policy are kept.
func RemoveWith(policy []byte, r Snippet, o Options) ([]byte, Snippet, []string, error) {
	if err := checkRemoval(r, o); err != nil {
		return nil, Snippet{}, nil, err
	}
	var d map[string]any
	if err := parseStd(policy, &d); err != nil {
		return nil, Snippet{}, nil, err
	}
	var rm Snippet
	var ops []map[string]any

	// Grants and nodeAttrs: the last equal occurrence of each entry.
	listOps := func(name string, want []map[string]any) []map[string]any {
		cur, _ := d[name].([]any)
		taken := map[int]bool{}
		var got []map[string]any
		for _, w := range want {
			nw := normalize(w)
			for i := len(cur) - 1; i >= 0; i-- {
				if !taken[i] && equalJSON(cur[i], nw) {
					taken[i] = true
					got = append(got, w)
					break
				}
			}
		}
		idx := slices.Sorted(maps.Keys(taken))
		for i := len(idx) - 1; i >= 0; i-- {
			ops = append(ops, map[string]any{"op": "remove", "path": fmt.Sprintf("/%s/%d", name, idx[i])})
		}
		return got
	}
	rm.Grants = listOps("grants", r.Grants)
	rm.NodeAttrs = listOps("nodeAttrs", r.NodeAttrs)

	// autoApprovers.services: whole keys whose every approver is named.
	aa, _ := d["autoApprovers"].(map[string]any)
	svcs, _ := aa["services"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(r.AutoApprovers.Services)) {
		if cur, ok := wholeKey(svcs[k], r.AutoApprovers.Services[k]); ok {
			if rm.AutoApprovers.Services == nil {
				rm.AutoApprovers.Services = map[string][]string{}
			}
			rm.AutoApprovers.Services[k] = cur
			ops = append(ops, map[string]any{"op": "remove", "path": "/autoApprovers/services/" + ptrEscape(k)})
		}
	}

	// tagOwners: whole keys whose every owner is named, and that nothing
	// left in the policy references (to a fixpoint: a removed key's owners
	// no longer reference anything).
	owners, _ := d["tagOwners"].(map[string]any)
	cand := map[string][]string{}
	for k, want := range r.TagOwners {
		if cur, ok := wholeKey(owners[k], want); ok {
			cand[k] = cur
		}
	}
	rest := removedView(d, rm, nil)
	var kept []string
	for changed := true; changed; {
		changed = false
		view := removedView(rest, Snippet{}, cand)
		for _, k := range slices.Sorted(maps.Keys(cand)) {
			if references(view, k) {
				delete(cand, k)
				kept = append(kept, k)
				changed = true
			}
		}
	}
	sort.Strings(kept)
	for _, k := range slices.Sorted(maps.Keys(cand)) {
		if rm.TagOwners == nil {
			rm.TagOwners = map[string][]string{}
		}
		rm.TagOwners[k] = cand[k]
		ops = append(ops, map[string]any{"op": "remove", "path": "/tagOwners/" + ptrEscape(k)})
	}

	if rm.Empty() {
		return policy, rm, kept, nil
	}
	v, err := hujson.Parse(policy)
	if err != nil {
		return nil, Snippet{}, nil, fmt.Errorf("policy: %w", err)
	}
	pb, _ := json.Marshal(ops)
	if err := v.Patch(pb); err != nil {
		return nil, Snippet{}, nil, fmt.Errorf("policy patch: %w", err)
	}
	v.Format()
	out := v.Pack()
	if err := VerifyRemovalOnly(policy, out, rm); err != nil {
		return nil, Snippet{}, nil, err
	}
	return out, rm, kept, nil
}

// wholeKey reports whether cur (a tagOwners or services value) is a
// non-empty list of strings every one of which want names, returning it.
func wholeKey(cur any, want []string) ([]string, bool) {
	l, ok := stringList(cur)
	if !ok || len(l) == 0 {
		return nil, false
	}
	for _, s := range l {
		if !slices.Contains(want, s) {
			return nil, false
		}
	}
	return l, true
}

// removedView is a copy of d without rm's grants, nodeAttrs and services
// keys, and without the tagOwners keys in drop: what the policy would
// reference once they are gone.
func removedView(d map[string]any, rm Snippet, drop map[string][]string) map[string]any {
	var c map[string]any
	b, _ := json.Marshal(d)
	json.Unmarshal(b, &c)
	if c == nil {
		c = map[string]any{}
	}
	dropList := func(name string, es []map[string]any) {
		cur, _ := c[name].([]any)
		for _, e := range es {
			ne := normalize(e)
			for i := len(cur) - 1; i >= 0; i-- {
				if equalJSON(cur[i], ne) {
					cur = append(cur[:i:i], cur[i+1:]...)
					break
				}
			}
		}
		if cur != nil {
			c[name] = cur
		}
	}
	dropList("grants", rm.Grants)
	dropList("nodeAttrs", rm.NodeAttrs)
	if aa, ok := c["autoApprovers"].(map[string]any); ok {
		if s, ok := aa["services"].(map[string]any); ok {
			for k := range rm.AutoApprovers.Services {
				delete(s, k)
			}
		}
	}
	if to, ok := c["tagOwners"].(map[string]any); ok {
		for k := range drop {
			delete(to, k)
		}
	}
	return c
}

// references reports whether any key or string value in v is tag, or
// tag followed by ":" (an ACL destination "tag:x:80"). tagOwners' own key
// for tag doesn't count, its owners do.
func references(v any, tag string) bool {
	var walk func(v any, top bool, inOwners bool) bool
	hit := func(s string) bool { return s == tag || strings.HasPrefix(s, tag+":") }
	walk = func(v any, top, inOwners bool) bool {
		switch x := v.(type) {
		case string:
			return hit(x)
		case []any:
			for _, e := range x {
				if walk(e, false, false) {
					return true
				}
			}
		case map[string]any:
			for k, e := range x {
				if !(inOwners && k == tag) && hit(k) {
					return true
				}
				if walk(e, false, top && k == "tagOwners") {
					return true
				}
			}
		}
		return false
	}
	return walk(v, true, false)
}

// VerifyRemovalOnly checks that after is before minus exactly the entries
// in removed: every other top-level key is unchanged and no section is
// added or dropped; each removed tagOwners and autoApprovers.services key
// is gone and had exactly the removed values, every other key is
// unchanged; grants and nodeAttrs are the old lists with the last equal
// occurrence of each removed entry deleted, in the same order; nothing
// was added. On failure the error lists the differences.
func VerifyRemovalOnly(before, after []byte, removed Snippet) error {
	var b, a map[string]any
	if err := parseStd(before, &b); err != nil {
		return err
	}
	if err := parseStd(after, &a); err != nil {
		return err
	}
	var diff []string
	for k, bv := range b {
		av, ok := a[k]
		switch {
		case !ok:
			diff = append(diff, "- "+k+" (removed)")
		case k == "tagOwners" || k == "grants" || k == "nodeAttrs" || k == "autoApprovers":
		case !equalJSON(bv, av):
			diff = append(diff, "~ "+k+" (modified)")
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			diff = append(diff, "+ "+k+" (added)")
		}
	}
	bt, _ := b["tagOwners"].(map[string]any)
	at, _ := a["tagOwners"].(map[string]any)
	diff = append(diff, diffRemovedKeys("tagOwners", bt, at, removed.TagOwners)...)
	ba, _ := b["autoApprovers"].(map[string]any)
	aa, _ := a["autoApprovers"].(map[string]any)
	for k, bv := range ba {
		if k == "services" {
			continue
		}
		if av, ok := aa[k]; !ok || !equalJSON(bv, av) {
			diff = append(diff, "~ autoApprovers."+k+" (modified)")
		}
	}
	for k := range aa {
		if _, ok := ba[k]; !ok {
			diff = append(diff, "+ autoApprovers."+k+" (added)")
		}
	}
	bs, _ := ba["services"].(map[string]any)
	as, _ := aa["services"].(map[string]any)
	if (ba["services"] == nil) != (aa["services"] == nil) {
		diff = append(diff, "~ autoApprovers.services (added or dropped)")
	}
	diff = append(diff, diffRemovedKeys("autoApprovers.services", bs, as, removed.AutoApprovers.Services)...)
	bg, _ := b["grants"].([]any)
	ag, _ := a["grants"].([]any)
	diff = append(diff, diffRemovedList("grants", bg, ag, removed.Grants)...)
	bn, _ := b["nodeAttrs"].([]any)
	an, _ := a["nodeAttrs"].([]any)
	diff = append(diff, diffRemovedList("nodeAttrs", bn, an, removed.NodeAttrs)...)
	if len(diff) > 0 {
		sort.Strings(diff)
		return &RemovalError{Diff: diff}
	}
	return nil
}

// diffRemovedKeys: after is before without exactly the keys in removed,
// each of which had exactly the removed values.
func diffRemovedKeys(name string, before, after map[string]any, removed map[string][]string) []string {
	var diff []string
	for k, vs := range removed {
		bv, ok := before[k]
		if !ok {
			diff = append(diff, "- "+name+"."+k+" (not in the policy)")
			continue
		}
		if !equalJSON(bv, vs) {
			diff = append(diff, "~ "+name+"."+k+" has "+compactJSON(bv)+", not the removed "+compactJSON(vs))
		}
		if _, ok := after[k]; ok {
			diff = append(diff, "~ "+name+"."+k+" (still present)")
		}
	}
	for k, bv := range before {
		if _, gone := removed[k]; gone {
			continue
		}
		if av, ok := after[k]; !ok {
			diff = append(diff, "- "+name+"."+k+" (removed, not named)")
		} else if !equalJSON(bv, av) {
			diff = append(diff, "~ "+name+"."+k+" (modified: "+compactJSON(bv)+" → "+compactJSON(av)+")")
		}
	}
	for k, av := range after {
		if _, ok := before[k]; !ok {
			diff = append(diff, "+ "+name+"."+k+" = "+compactJSON(av)+" (added)")
		}
	}
	return diff
}

// diffRemovedList: after is before with the last equal occurrence of each
// removed entry deleted, the rest in order.
func diffRemovedList(name string, before, after []any, removed []map[string]any) []string {
	want := slices.Clone(before)
	var diff []string
	for _, r := range removed {
		nr := normalize(r)
		found := false
		for i := len(want) - 1; i >= 0; i-- {
			if equalJSON(want[i], nr) {
				want = append(want[:i:i], want[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			diff = append(diff, fmt.Sprintf("- %s: %s (not in the policy)", name, compactJSON(r)))
		}
	}
	if !equalJSON(want, after) && !(len(want) == 0 && len(after) == 0) {
		diff = append(diff, fmt.Sprintf("~ %s: the result is not the policy minus the removed entries (%d entries, want %d)", name, len(after), len(want)))
	}
	return diff
}

// RemovalError: the result is not the policy minus the named entries.
type RemovalError struct{ Diff []string }

func (e *RemovalError) Error() string {
	return "policy removal refused: the result is not exactly the policy minus the entries tailworks wrote:\n  " + strings.Join(e.Diff, "\n  ")
}

// Remove takes r out of the tailnet's policy: read (with ETag) → remove →
// verify → validate → write with If-Match. A no-op when the policy holds
// none of r (as RemoveWith decides).
func Remove(ctx context.Context, api API, r Snippet, o Options) (RemoveResult, error) {
	var res RemoveResult
	if err := checkRemoval(r, o); err != nil {
		return res, err
	}
	cur, etag, err := api.GetPolicyHuJSON(ctx)
	if err != nil {
		return res, fmt.Errorf("read policy: %w", err)
	}
	res.OldETag, res.Before = etag, cur
	next, rm, kept, err := RemoveWith(cur, r, o)
	if err != nil {
		return res, err
	}
	res.Removed, res.Kept = rm, kept
	if rm.Empty() || bytes.Equal(next, cur) {
		res.NewETag = etag
		return res, nil
	}
	if err := api.ValidatePolicy(ctx, next); err != nil {
		return res, fmt.Errorf("validate: %w", err)
	}
	ne, err := api.SetPolicy(ctx, next, etag)
	if err != nil {
		return res, fmt.Errorf("remove (If-Match %s): %w", etag, err)
	}
	res.Changed, res.NewETag = true, ne
	return res, nil
}

// RemoveRetry is Remove, read and computed once more when the policy
// changed between the read and the write. A second conflict is
// ErrConflict; nothing was written.
func RemoveRetry(ctx context.Context, api API, r Snippet, o Options) (RemoveResult, error) {
	res, err := Remove(ctx, api, r, o)
	if err == nil || !IsPreconditionFailed(err) {
		return res, err
	}
	res, err = Remove(ctx, api, r, o)
	if err != nil && IsPreconditionFailed(err) {
		return res, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return res, err
}

// ParseSnippet reads a snippet rendered by Snippet.HuJSON (the
// policy_apply audit record's "added") back.
func ParseSnippet(h string) (Snippet, error) {
	var s Snippet
	if strings.TrimSpace(h) == "" {
		return s, nil
	}
	std, err := hujson.Standardize([]byte("{" + h + "}"))
	if err != nil {
		return s, fmt.Errorf("policy snippet: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(std))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("policy snippet: %w", err)
	}
	return s, nil
}
