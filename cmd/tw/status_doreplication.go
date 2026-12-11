package main

import "fmt"

// tw status' line for a workload's replicated DO storage (ADR-056,
// hostd/docluster.go): nothing while it is replicated (or the host has no
// bucket), ✗ while the bucket is unreachable (the workload is down until
// it answers), ! when the workload stays on local disk although the host
// has a bucket.
func doReplicationLine(state, detail string) string {
	switch state {
	case "bucket_unreachable":
		return fmt.Sprintf("    ✗ DO storage bucket unreachable: %s\n", tsafe(detail))
	case "local":
		return fmt.Sprintf("    ! DO storage on local disk, not replicated: %s\n", tsafe(detail))
	}
	return ""
}
