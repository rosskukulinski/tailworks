package gen

import (
	"fmt"
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// Cluster puts a workload's workerd in workerd's experimental cluster mode
// (ADR-056, docs/do-replication.md): every Durable Object's
// SQLite commits are uploaded to a bucket before their output is released,
// and an object restores from the bucket on whichever instance claims it
// next. hostd sets it only when the operator configured a bucket
// (tw-hostd -do-bucket), the workload has Durable Objects and its DO
// directory holds nothing from before (HasPreClusterObjects).
//
// The bucket is reached through hostd's loopback proxy (hostd/dobucket):
// Endpoint is the proxy, and the credentials are the proxy's own, never
// the bucket's.
type Cluster struct {
	// Bucket is s3://<bucket>/<prefix><tenant>/<workload>.
	Bucket string
	// Endpoint is the proxy's URL; Region the region workerd signs for.
	Endpoint, Region string
	// AccessKeyID and SecretAccessKey open the proxy only.
	AccessKeyID, SecretAccessKey string
	// Key is the cluster key (hex, 32 bytes): instances of one workload
	// only. The address is loopback, set per start (--cluster-addr).
	Key string
	// StopTimeoutMs is how long a SIGTERM'd instance takes to hand its
	// objects off and exit (workerd's stopTimeoutMs).
	StopTimeoutMs int
	// TimeDivisor is workerd's unsafeTimeDivisor (tests; 0 or 1 = off).
	TimeDivisor int

	// DegradeOnLeaseLoss sets degradeOnLeaseLoss: an instance that cannot
	// keep its lease stops its Durable Objects and keeps serving the rest
	// (#696). Only the patched workerd has the field
	// (ADR-patched-workerd); a stock one refuses the config, so hostd sets
	// it only when the binary it starts has it (internal/workerdcaps).
	DegradeOnLeaseLoss bool
}

// clusterSection is config.capnp's `cluster = (...)` line ("" without one).
// Every value is per workload, never per start: the per-start address is
// --cluster-addr.
func clusterSection(o Options) string {
	cl := o.Cluster
	if cl == nil || o.Guest != nil {
		return ""
	}
	opts := []string{
		"aws_endpoint=" + cl.Endpoint,
		"aws_region=" + cl.Region,
		"aws_access_key_id=" + cl.AccessKeyID,
		"aws_secret_access_key=" + cl.SecretAccessKey,
	}
	q := make([]string, len(opts))
	for i, s := range opts {
		q[i] = cq(s)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  cluster = (bucket = %s, bucketOptions = [%s], address = \"127.0.0.1:0\", key = %s", cq(cl.Bucket), strings.Join(q, ", "), cq(cl.Key))
	if cl.StopTimeoutMs > 0 {
		fmt.Fprintf(&b, ", stopTimeoutMs = %d", cl.StopTimeoutMs)
	}
	if cl.TimeDivisor > 1 {
		fmt.Fprintf(&b, ", unsafeTimeDivisor = %d", cl.TimeDivisor)
	}
	if cl.DegradeOnLeaseLoss {
		b.WriteString(", degradeOnLeaseLoss = true")
	}
	b.WriteString("),\n")
	return b.String()
}

// HasDurableObjects reports whether app's workerd keeps anything in DO
// storage: Durable Object classes, platform stores (D1, KV: objects of
// __tw_store) or Workflows. Only those gain from cluster mode; it would
// put the rest at the bucket's mercy for nothing.
func HasDurableObjects(app *bundle.App) bool {
	return len(app.Classes) > 0 || len(app.Stores) > 0 || len(app.Workflows) > 0
}
