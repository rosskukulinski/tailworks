package main

import (
	"context"
	"net/url"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// A linked `tw status` lists mgmt's tenants, hosts and each tenant's latest
// deployments. A list that fails is reported as unknown with its error, and
// status is then not healthy: it used to read as an empty list, so a
// failed request printed "healthy · 0 deployments" (#670).

// remoteStatusLists is those lists. tenantsErr and hostsErr are "" when
// the list worked; a tenant's DeploymentsError likewise.
func remoteStatusLists(ctx context.Context, s *state) (tenants []remoteTenant, tenantsErr string, hosts []mgmt.Host, hostsErr string) {
	refs, err := remoteTenantRefs(ctx, s)
	if err != nil {
		tenantsErr = err.Error()
	} else {
		s.remoteTenants = refs
	}
	hosts, err = listAll[mgmt.Host](ctx, s.mgmt(), "/v1/hosts", 0)
	if err != nil {
		hostsErr = err.Error()
	}
	tenants = []remoteTenant{}
	for _, t := range refs {
		tv := remoteTenant{TenantRef: t}
		tv.Deployments, err = listAll[mgmt.DeploymentView](ctx, s.mgmt(), "/v1/deployments?latest=true&tenant="+url.QueryEscape(t.TenantID), 0)
		if err != nil {
			tv.DeploymentsError = err.Error()
		}
		tenants = append(tenants, tv)
	}
	return tenants, tenantsErr, hosts, hostsErr
}

// remoteListFailure is the first failed list of a linked tw status, ""
// when every list worked.
func remoteListFailure(tenantsErr, hostsErr string, tenants []remoteTenant) string {
	switch {
	case tenantsErr != "":
		return "tenants: " + tenantsErr
	case hostsErr != "":
		return "hosts: " + hostsErr
	}
	for _, t := range tenants {
		if t.DeploymentsError != "" {
			return "deployments of " + t.Tailnet + ": " + t.DeploymentsError
		}
	}
	return ""
}

// remoteStatusErr is a linked tw status's exit error: a failed list first
// (it may be why no host looks live), then no live host.
func remoteStatusErr(s *state, failed string, live int) error {
	if failed != "" {
		return fail("unhealthy", "tw status could not list "+failed).withFix("tw status   (again: a 429 rate_limited or 503 store_unavailable is transient)")
	}
	if live == 0 {
		return fail("unhealthy", "no live host at "+s.Link.Endpoint).withFix("tw status on the host")
	}
	return nil
}
