package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// `tw undeploy <workload> --purge-storage` (issue #834): undeploy the
// workload if it still runs, then delete its Durable Object storage
// (DELETE /v1/tenants/{id}/workloads/{w}/storage) on every host that ran
// it. Unlike --forget, its deployment history, stores, queues and secrets
// stay. A plain undeploy keeps the storage, so a deploy again on the same
// host resumes it (#577).

// confirmPurgeStorage asks before purging workload's DO storage
// (confirm.go): it can't be undone.
func confirmPurgeStorage(f *flags, yes bool, workload string) error {
	return confirmDestroy(f, yes, "purging workload "+workload+"'s storage deletes its Durable Object data on every host that ran it (and in the DO bucket); its deployment history, stores and secrets stay", workload,
		"tw undeploy "+workload+" --purge-storage")
}

// purgeWorkloadStorage purges the (stopped) workload's DO storage and
// prints where. undeployed is the deployment just undeployed ("" if it was
// stopped already), killed how many objects that killed.
func purgeWorkloadStorage(ctx context.Context, f *flags, s *state, tenantID, workload, reason, undeployed string, killed int, t0 time.Time) error {
	u := "/v1/tenants/" + url.PathEscape(tenantID) + "/workloads/" + url.PathEscape(workload) + "/storage"
	if reason != "" {
		u += "?" + url.Values{"reason": {reason}}.Encode()
	}
	var res mgmt.WorkloadStoragePurged
	if err := s.mgmt().DoHeaders(ctx, "DELETE", u, nil, &res, map[string]string{"Tw-Actor": actor()}); err != nil {
		return err
	}
	out := map[string]any{"workload": workload, "storagePurged": res, "timingsMs": map[string]float64{"total": ms(time.Since(t0))}}
	if undeployed != "" {
		out["deploymentID"] = undeployed
	}
	emit(f, out, func() {
		if undeployed != "" {
			fmt.Printf("✓ undeployed %s (%s) · %d objects killed\n", tsafe(workload), tsafe(undeployed), killed)
		}
		where := "no host ran it"
		if len(res.Hosts) > 0 {
			where = "its hosts delete it at their next heartbeat (" + tsafe(strings.Join(res.Hosts, ", ")) + ")"
		}
		fmt.Printf("✓ purging %s's Durable Object storage · %s\n", tsafe(workload), where)
	})
	return nil
}
