package mgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/internal/policy"
)

// Forgetting a workload's tailnet policy entries (issue #850): the forget
// removes the entries `tw policy --apply` / `tw deploy --apply-policy`
// wrote for it that no other workload's latest deployment needs. This is
// the one exception to RT-06 (policy writes are additive); see
// security/LEDGER.md C12 and internal/policy/remove.go for the write.
//
// Which entries are tailworks'? Only ones a policy_apply audit record of
// the tenant says it wrote: the record's "added" is exactly what that
// write appended (policy.Missing: nothing the policy already had). An
// entry the operator wrote is in no such record, so it is never named.
// With audit retention on (opt-in), entries whose record was pruned are
// no longer known to be tailworks' and stay.
//
// The candidates are the entries of those records that were written for
// this workload, or that its latest deployment needs (an entry another
// workload's apply wrote first). From them goes everything any other
// workload's latest deployment (stopped ones too, in every tenant on the
// same tailnet) needs, recomputed from its bundle as its preflight does:
// tagOwners for each of its tags and connects targets; grants from its
// tags to its connects targets and the caller grant to its workload tags
// (matched on any src/dst pair, whatever the ports); the funnel nodeAttrs
// for a public workload; its Service's approver. Tenants' owner tags and
// tailworks' reserved tags never go.
//
// The write itself (policy.RemoveRetry) removes only exact, whole entries
// still as tailworks wrote them, keeps any tag the rest of the policy uses,
// and is verified as removal-only before it is validated and written with
// If-Match. Only an admin's forget writes the policy, as only an admin may
// run tw policy --apply; a tenant deployer's forget reports the entries
// instead. A failure never fails the forget: the answer says what stays.
//
// What this can't see: a deploy of another workload that starts needing
// an entry between the needs read and the write, without writing the
// policy itself (the entry was there). Its next preflight reports the
// entry missing, and tw deploy --apply-policy adds it back.

// forgetPolicyOpts: how the forget treats the tailnet policy.
type forgetPolicyOpts struct {
	// Keep: leave the tailnet policy alone (tw undeploy --forget --keep-policy).
	Keep bool
	// Admin: the caller may write the tailnet policy (admin role).
	Admin bool
}

// forgetPolicyNeeds is what a deployment needs of the tailnet policy.
type forgetPolicyNeeds struct {
	tags     map[string]bool
	pairs    map[[2]string]bool // grant src → dst
	services map[string]bool
}

func newForgetPolicyNeeds() forgetPolicyNeeds {
	return forgetPolicyNeeds{tags: map[string]bool{}, pairs: map[[2]string]bool{}, services: map[string]bool{}}
}

func (n forgetPolicyNeeds) add(o forgetPolicyNeeds) {
	for k := range o.tags {
		n.tags[k] = true
	}
	for k := range o.pairs {
		n.pairs[k] = true
	}
	for k := range o.services {
		n.services[k] = true
	}
}

// grant reports whether g lets any src → dst pair n needs through.
func (n forgetPolicyNeeds) grant(g map[string]any) bool {
	for _, s := range forgetPolicyStrs(g["src"]) {
		for _, d := range forgetPolicyStrs(g["dst"]) {
			if n.pairs[[2]string{s, d}] {
				return true
			}
		}
	}
	return false
}

// nodeAttr reports whether e targets a tag n uses (funnel on tag:tw-public).
func (n forgetPolicyNeeds) nodeAttr(e map[string]any) bool {
	return slices.ContainsFunc(forgetPolicyStrs(e["target"]), func(t string) bool { return n.tags[t] })
}

func forgetPolicyStrs(v any) []string {
	var out []string
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &out)
	return out
}

// forgetPolicyNeedsOf is what deployment d (of tenant t) needs, from its
// bundle and namespaces, as PreflightBundle derives its preflight.
func (m *Mgmt) forgetPolicyNeedsOf(ctx context.Context, t Tenant, d Deployment) (forgetPolicyNeeds, error) {
	n := newForgetPolicyNeeds()
	if len(d.Bundle) == 0 {
		full, err := m.store.GetDeployment(ctx, d.ID)
		if err != nil {
			return n, fmt.Errorf("deployment %s of %s: %w", d.ID, d.Workload, err)
		}
		d = full
	}
	classes := slices.Clone(d.Namespaces)
	var cfg *TwConfig
	if len(d.Bundle) > 0 {
		if c, err := BundleConfig(d.Bundle); err == nil {
			cfg = c
		}
	}
	public := false
	if cfg != nil {
		if len(classes) == 0 {
			classes = cfg.Classes()
		}
		pub, err := bundlePublic(cfg)
		public = err != nil || pub != nil // unreadable: assume it needs it
		if name, err := applyTeamService(t, cfg, d.Workload, slices.Clone(classes)); err == nil && name != "" {
			n.services[name] = true
		}
	}
	if public {
		n.tags[PublicTag] = true
	}
	var srcs []string
	for _, c := range classes {
		for _, tag := range c.Tags {
			n.tags[tag] = true
			if !slices.Contains(srcs, tag) {
				srcs = append(srcs, tag)
			}
			if c.Class == WorkloadNamespace {
				n.pairs[[2]string{CallerSrc, tag}] = true
			}
		}
		if c.Service != "" {
			n.services[c.Service] = true
		}
	}
	if public && !slices.Contains(srcs, PublicTag) {
		srcs = append(srcs, PublicTag)
	}
	if cfg != nil {
		for _, dst := range ConnectTargets(cfg.Tailnet.Connects) {
			if strings.HasPrefix(dst, "tag:") {
				n.tags[dst] = true
			}
			for _, s := range srcs {
				n.pairs[[2]string{s, dst}] = true
			}
		}
	}
	return n, nil
}

// forgetPolicyWritten is what policy_apply records of tenant t say
// tailworks wrote, kept where mine says so (written for the workload, or
// needed by it).
func (m *Mgmt) forgetPolicyWritten(ctx context.Context, t Tenant, workload string, need forgetPolicyNeeds) (policy.Snippet, error) {
	var out policy.Snippet
	recs, err := m.store.ListAudit(ctx, AuditFilter{Chain: "mgmt", TenantID: t.ID, Kinds: []string{"policy_apply"}})
	if err != nil {
		return out, err
	}
	addOwners := func(m *map[string][]string, k string, vs []string) {
		if *m == nil {
			*m = map[string][]string{}
		}
		for _, v := range vs {
			if !slices.Contains((*m)[k], v) {
				(*m)[k] = append((*m)[k], v)
			}
		}
	}
	addEntry := func(l *[]map[string]any, e map[string]any) {
		for _, x := range *l {
			if policy.EntryHuJSON(x) == policy.EntryHuJSON(e) {
				return
			}
		}
		*l = append(*l, e)
	}
	for _, r := range recs {
		if r.Chain != "mgmt" || r.Kind != "policy_apply" || r.Code != "" {
			continue
		}
		// Only this tenant's writes: not a record of an earlier tenant
		// that had the same ID.
		if ts, err := time.Parse(time.RFC3339Nano, r.TS); err != nil || (t.CreatedAt > 0 && ts.UnixMilli() < t.CreatedAt-1000) {
			continue
		}
		var d struct {
			Workload string `json:"workload"`
			OK       bool   `json:"ok"`
			Changed  bool   `json:"changed"`
			Added    string `json:"added"`
		}
		if json.Unmarshal(r.Detail, &d) != nil || !d.OK || !d.Changed {
			continue
		}
		s, err := policy.ParseSnippet(d.Added)
		if err != nil {
			continue
		}
		mine := d.Workload == workload
		for k, vs := range s.TagOwners {
			if mine || need.tags[k] {
				addOwners(&out.TagOwners, k, vs)
			}
		}
		for _, g := range s.Grants {
			if mine || need.grant(g) {
				addEntry(&out.Grants, g)
			}
		}
		for _, e := range s.NodeAttrs {
			if mine || need.nodeAttr(e) {
				addEntry(&out.NodeAttrs, e)
			}
		}
		for k, vs := range s.AutoApprovers.Services {
			if mine || need.services[k] {
				addOwners(&out.AutoApprovers.Services, k, vs)
			}
		}
	}
	return out, nil
}

// forgetPolicyOthers is what every other workload's latest deployment on
// t's tailnet needs, and the tags that are never removed (tenants' owner
// tags, tailworks' reserved ones).
func (m *Mgmt) forgetPolicyOthers(ctx context.Context, t Tenant, workload string) (forgetPolicyNeeds, error) {
	all := newForgetPolicyNeeds()
	tenants, err := m.store.ListTenants(ctx, Page{})
	if err != nil {
		return all, err
	}
	for _, tn := range tenants {
		if publicTailnet(tn) != publicTailnet(t) {
			continue
		}
		if tn.OwnerTag != "" {
			all.tags[tn.OwnerTag] = true
		}
		latest, err := m.store.LatestDeployments(ctx, tn.ID)
		if err != nil {
			return all, err
		}
		for _, d := range latest {
			if tn.ID == t.ID && d.Workload == workload {
				continue
			}
			n, err := m.forgetPolicyNeedsOf(ctx, tn, d)
			if err != nil {
				return all, err
			}
			all.add(n)
		}
	}
	return all, nil
}

// forgetPolicyRemoval is the snippet to remove: written minus what others
// need and the tags that never go.
func forgetPolicyRemoval(written policy.Snippet, others forgetPolicyNeeds) policy.Snippet {
	var r policy.Snippet
	keep := func(tag string) bool { return others.tags[tag] || IsReservedTag(tag) || tag == "tag:tw" }
	for k, vs := range written.TagOwners {
		if keep(k) {
			continue
		}
		if r.TagOwners == nil {
			r.TagOwners = map[string][]string{}
		}
		r.TagOwners[k] = vs
	}
	for _, g := range written.Grants {
		if !others.grant(g) {
			r.Grants = append(r.Grants, g)
		}
	}
	for _, e := range written.NodeAttrs {
		if !others.nodeAttr(e) {
			r.NodeAttrs = append(r.NodeAttrs, e)
		}
	}
	for k, vs := range written.AutoApprovers.Services {
		if others.services[k] {
			continue
		}
		if r.AutoApprovers.Services == nil {
			r.AutoApprovers.Services = map[string][]string{}
		}
		r.AutoApprovers.Services[k] = vs
	}
	return r
}

// forgetPolicy removes the workload's policy entries after the forget
// (need: what its latest deployment needed, read before). It returns
// the entries removed (HuJSON) and, when some tailworks wrote stay, why.
func (m *Mgmt) forgetPolicy(ctx context.Context, t Tenant, workload string, need forgetPolicyNeeds, o forgetPolicyOpts, by string) (string, string) {
	if o.Keep {
		return "", ""
	}
	written, err := m.forgetPolicyWritten(ctx, t, workload, need)
	if err != nil {
		return "", fmt.Sprintf("can't read which tailnet policy entries tailworks wrote for %s (%v); the policy is unchanged", workload, err)
	}
	if written.Empty() {
		return "", ""
	}
	others, err := m.forgetPolicyOthers(ctx, t, workload)
	if err != nil {
		return "", fmt.Sprintf("can't tell which tailnet policy entries other workloads need (%v); the policy is unchanged. Entries tailworks wrote for %s:\n%s", err, workload, written.HuJSON())
	}
	r := forgetPolicyRemoval(written, others)
	if r.Empty() {
		return "", ""
	}
	if !o.Admin {
		return "", "only a tailworks admin's forget writes the tailnet policy; these entries tailworks wrote for " + workload + " are used by no other workload, remove them yourself (tw undeploy --forget as an admin, or the admin console):\n" + r.HuJSON()
	}
	popts := callerGrantOptions(policy.Options{Headscale: t.Headscale()})
	fail := func(code, msg string) (string, string) {
		m.audit(ctx, AuditRecord{TenantID: t.ID, Kind: "policy_remove", Code: code, ActingFor: by},
			map[string]any{"workload": workload, "ok": false, "error": msg, "by": by})
		return "", msg + "; the policy is unchanged. Entries to remove yourself:\n" + r.HuJSON()
	}
	api, err := m.broker.API(ctx, t, purposePolicy)
	if err != nil {
		return fail("policy_unavailable", fmt.Sprintf("can't reach the tenant's policy: %v", err))
	}
	pa, ok := api.(policy.API)
	if !ok {
		return fail("policy_write_denied", "the tenant's credential can't write the tailnet policy")
	}
	rr, err := policy.RemoveRetry(ctx, pa, r, popts)
	switch {
	case errors.Is(err, policy.ErrConflict):
		return fail("policy_conflict", err.Error())
	case err != nil && policy.IsForbidden(err):
		return fail("policy_write_denied", fmt.Sprintf("the tenant's OAuth client may not write the tailnet policy (it needs the Policy File write scope): %v", err))
	case err != nil:
		return fail("policy_apply_failed", err.Error())
	}
	removed := rr.Removed.HuJSON()
	m.audit(ctx, AuditRecord{TenantID: t.ID, Kind: "policy_remove", ActingFor: by}, map[string]any{"workload": workload,
		"ok": true, "changed": rr.Changed, "removed": removed, "kept": rr.Kept, "oldETag": rr.OldETag, "newETag": rr.NewETag, "by": by})
	m.policies.Invalidate(t.ID)
	note := ""
	if len(rr.Kept) > 0 {
		note = "kept in tagOwners, still used elsewhere in the tailnet policy: " + strings.Join(rr.Kept, ", ")
	}
	return removed, note
}
