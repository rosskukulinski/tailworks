package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/internal/termsafe"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// `tw undeploy <workload> --forget` (issue #840): undeploy the workload if
// it still runs, then forget it (DELETE /v1/tenants/{id}/workloads/{w}):
// its deployment history, killed objects, stores (KV, D1, R2), the queues
// only it declared, and secrets are deleted, and every host that ran it
// deletes its Durable Object storage, and the tailnet policy entries tw
// policy --apply wrote for it that no other workload needs are removed
// (#850; --keep-policy keeps them). Only the audit log stays.

// confirmForget asks before forgetting workload (confirm.go): it can't be
// undone.
func confirmForget(f *flags, yes bool, workload string) error {
	return confirmDestroy(f, yes, "forgetting workload "+workload+" deletes its Durable Object data, its KV, D1 and R2 stores, the queues only it uses, its secrets, its deployment history and the tailnet policy entries tailworks wrote for it that no other workload needs (only the audit log stays)", workload,
		"tw undeploy "+workload+" --forget")
}

// forgetWorkload forgets the (stopped) workload and prints what went.
// undeployed is the deployment just undeployed ("" if it was stopped
// already), killed how many objects that killed.
func forgetWorkload(ctx context.Context, f *flags, s *state, tenantID, workload, reason string, keepPolicy bool, undeployed string, killed int, t0 time.Time) error {
	u := "/v1/tenants/" + url.PathEscape(tenantID) + "/workloads/" + url.PathEscape(workload)
	q := url.Values{}
	if reason != "" {
		q.Set("reason", reason)
	}
	if keepPolicy {
		q.Set("keepPolicy", "true")
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var res mgmt.WorkloadForgotten
	if err := s.mgmt().DoHeaders(ctx, "DELETE", u, nil, &res, map[string]string{"Tw-Actor": actor()}); err != nil {
		return err
	}
	out := map[string]any{"workload": workload, "forgotten": res, "timingsMs": map[string]float64{"total": ms(time.Since(t0))}}
	if undeployed != "" {
		out["deploymentID"] = undeployed
	}
	emit(f, out, func() {
		if undeployed != "" {
			fmt.Printf("✓ undeployed %s (%s) · %d objects killed\n", tsafe(workload), tsafe(undeployed), killed)
		}
		where := "no host ran it"
		if len(res.Hosts) > 0 {
			where = "its hosts delete its Durable Object storage at their next heartbeat (" + tsafe(strings.Join(res.Hosts, ", ")) + ")"
		}
		fmt.Printf("✓ forgot %s · %d deployments, %d objects, %d stores, %d queues and %d secrets deleted · %s\n",
			tsafe(workload), res.Deployments, res.Objects, res.Stores, res.Queues, res.Secrets, where)
		if res.PolicyRemoved != "" {
			fmt.Printf("✓ removed from the tailnet policy (no other workload needs them):\n%s", termsafe.Text(res.PolicyRemoved))
		}
		if res.PolicyNotRemoved != "" {
			fmt.Printf("! tailnet policy entries stay: %s\n", termsafe.Text(res.PolicyNotRemoved))
		}
	})
	return nil
}
