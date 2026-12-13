package hostd

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
)

// Egress refusals (issue #914, ADR-049/ADR-052 amendment of 2026-12-13):
// every refusal is counted on the host and, but for a flow-cap refusal,
// audited as one deny record; a workload's refused flood is one record
// per episode (auditFlowCap). A Node app's CONNECT is split into its
// fetch() (HTTP ports) and raw TCP (everything else), which needs the
// workload's tailnet.egress.tcp.

// errStatus entries (http.go) for the egress codes of #914, for when one
// reaches a hostd response (asAPIError) rather than netd's own.
func init() {
	errStatus[netd.CodeTCPEgressUnavailable] = 403
	errStatus[netd.CodeInternetFlowLimit] = 429
}

// nodeHTTPPort reports whether a Node app's CONNECT to this port is its
// HTTP(S) egress: Node's fetch() and http(s) under NODE_USE_ENV_PROXY
// tunnel every request, even http://, so the proxy can't tell a request
// from a socket by anything but the port.
func nodeHTTPPort(port string) bool {
	return port == "80" || port == "443"
}

// nodeDialEgress dials a Node app's CONNECT tunnel: as HTTP(S) egress for
// host:80 and host:443 (DialEgress, fetch()'s policy), and as a raw TCP
// socket for any other port (DialEgressTCP: an internet destination needs
// tailnet.egress.tcp, like connect() from a Worker).
func (h *Host) nodeDialEgress(ctx context.Context, reg *netd.Registry, id, dst string) (net.Conn, error) {
	if _, port, err := net.SplitHostPort(dst); err == nil && nodeHTTPPort(port) {
		return reg.DialEgress(ctx, id, dst)
	}
	return reg.DialEgressTCP(ctx, id, dst)
}

// auditEgressDeny records an egress refusal of o to dst: the host's
// refusal counter, and a deny record with the code. An
// internet_flow_limit refusal is counted but not recorded here: netd rolls
// a workload's refused flood into one episode (auditFlowCap), so the cap
// can't grow the chain (the rule LEDGER C03 pins for public ingress).
func (h *Host) auditEgressDeny(o *object, dst, code, traceID string) {
	h.tel.egressRefused(o, code)
	if code == netd.CodeInternetFlowLimit {
		return
	}
	h.audit.add(mgmtapi.AuditRecord{ObjectID: o.ID, Kind: "deny", Dst: dst, Code: code, TraceID: traceID})
}

// auditFlowCap is netd's InternetConfig.OnFlowCap: one deny record per
// episode of a workload over its internet flow cap, attributed to the
// first refused object, with the count, the duration and the cap in the
// note. netd already logged the episode's start and end.
func (h *Host) auditFlowCap(ev netd.InternetFlowCap) {
	h.mu.Lock()
	o := h.byNetd[ev.Object]
	h.mu.Unlock()
	id := ev.Object
	if o != nil {
		id = o.ID
	}
	dur := ev.To.Sub(ev.From).Round(time.Millisecond)
	h.audit.add(mgmtapi.AuditRecord{ObjectID: id, Kind: "deny", Dst: ev.Dst, Code: netd.CodeInternetFlowLimit, TraceID: newTraceID(),
		Detail: mgmtapi.Note(fmt.Sprintf("internet flow cap: %d new internet flows refused over %s (cap %g/s, bursts of %d); a refused flood is one record per episode", ev.Refused, dur, ev.Rate, ev.Burst))})
}

// egressRefused counts one egress refusal of o with code on
// tw.platform.host.egress_refused (metrics_sli.go).
func (t *telemetry) egressRefused(o *object, code string) {
	if t == nil || o == nil || t.plat.egressRefused == nil {
		return
	}
	t.plat.egressRefused.Add(1, o.TenantID, o.Workload, code)
}
