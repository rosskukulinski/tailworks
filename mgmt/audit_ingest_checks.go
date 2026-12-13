package mgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"
)

// Audit ingest checks (issue #879; security/audit-2026-12 security-mgmt
// SM-04, LEDGER H-audit-servedby).
//
// A host may append records only about workloads it has been assigned
// (IngestAudit refuses the rest: 403 audit_object_foreign). A host that was
// assigned a workload earlier may still append records about its objects:
// its last records are in flight when the workload moves, and refusing them
// would lose the end of the story. But a host that writes about an object
// long after losing it, or dates a record far from mgmt's clock, is placing
// records in another host's timeline, with mgmt's clock as the only
// defence. mgmt keeps every such record (forensic completeness) and notes
// what it saw beside it, in AuditRecord.Ingest:
//
//   - servedByStale: the host was not assigned the object's workload when
//     the record arrived, and had not been for AuditTSPast: the deploy that
//     moved the workload, or the undeploy that stopped it, is older than
//     that. assignedTo is the host that is assigned it now ("" when none).
//   - tsOriginal, tsClamp: the record's own ts was more than AuditTSPast
//     behind the store clock ("past"), more than AuditTSFuture ahead
//     ("future") or not an RFC 3339 time ("invalid"), so the record is
//     indexed at the edge of that window (AuditRecord.TS) instead, where
//     cross-chain queries order and filter by ts. tsOriginal is what the
//     host wrote (raw keeps it too). A ts that is not a date-time at all
//     fails the spec's format, so the request validator refuses its batch
//     before IngestAudit (validate_requests.go, #970); "invalid" is then a
//     date-time Go does not read (a leap second, a lowercase t or z).
//
// The note is mgmt's, like seq and chain: outside the hashed body, so the
// chain verifies with or without it. Strict refusal is a decision for the
// retention design (#879).

// AuditTSPast and AuditTSFuture bound where a host-supplied ts may place a
// record relative to mgmt's store clock, and AuditTSPast is also how long a
// host that lost an assignment still writes about it at face value. A host
// flushes its records with every heartbeat and queues them while mgmt is
// unreachable, so a host that kept its lease through a blip
// (NamespaceLeaseTTL) delivers records that old legitimately, plus the
// host-to-mgmt clock allowance (FenceMargin); a host's clock may run ahead
// by that allowance. ADR-028 "Timing relations", TestTimingRelations.
const (
	AuditTSPast   = 60 * time.Second
	AuditTSFuture = 5 * time.Second
)

// AuditIngest is what mgmt noted about a host record when it stored it
// (the package comment above). Nil on most records.
type AuditIngest struct {
	// ServedByStale: the host was no longer assigned the object's workload
	// (and had not been for AuditTSPast); AssignedTo is the host that is,
	// "" when the workload is undeployed.
	ServedByStale bool   `json:"servedByStale,omitempty"`
	AssignedTo    string `json:"assignedTo,omitempty"`
	// TSOriginal is the record's own ts when mgmt indexed the record at
	// the edge of its window instead; TSClamp says why: "past", "future"
	// or "invalid".
	TSOriginal string `json:"tsOriginal,omitempty"`
	TSClamp    string `json:"tsClamp,omitempty"`
}

// Values of AuditIngest.TSClamp.
const (
	TSClampPast    = "past"
	TSClampFuture  = "future"
	TSClampInvalid = "invalid"
)

// auditIngestChecks runs the checks for one batch from one host: the store
// clock is read once, and each workload's assignment is looked up once.
type auditIngestChecks struct {
	m      *Mgmt
	hostID string
	now    time.Time
	assign map[string]AuditIngest // by tenant/workload: the servedBy part of the note
}

func (m *Mgmt) newAuditIngestChecks(hostID string) *auditIngestChecks {
	return &auditIngestChecks{m: m, hostID: hostID, now: m.now(), assign: map[string]AuditIngest{}}
}

// record returns the ts to index the record under and mgmt's note on it
// (nil when there is nothing to note). ts is the record's own ts as
// submitted; o is its object, nil when it names none.
func (c *auditIngestChecks) record(ctx context.Context, ts any, o *Object) (string, *AuditIngest) {
	var n AuditIngest
	indexed := c.clampTS(ts, &n)
	if o != nil {
		c.assignment(ctx, o, &n)
	}
	if n == (AuditIngest{}) {
		return indexed, nil
	}
	return indexed, &n
}

// clampTS places ts within [now-AuditTSPast, now+AuditTSFuture]: a ts
// inside the window is indexed as written; one outside, or one that is
// not a time, is indexed at the window's edge (now, when invalid) and
// noted in n.
func (c *auditIngestChecks) clampTS(ts any, n *AuditIngest) string {
	s, ok := ts.(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if !ok || err != nil {
		n.TSOriginal, n.TSClamp = auditTSOriginal(ts), TSClampInvalid
		return c.now.UTC().Format(time.RFC3339Nano)
	}
	switch {
	case t.After(c.now.Add(AuditTSFuture)):
		n.TSOriginal, n.TSClamp = s, TSClampFuture
		return c.now.Add(AuditTSFuture).UTC().Format(time.RFC3339Nano)
	case t.Before(c.now.Add(-AuditTSPast)):
		n.TSOriginal, n.TSClamp = s, TSClampPast
		return c.now.Add(-AuditTSPast).UTC().Format(time.RFC3339Nano)
	}
	return s
}

// auditTSOriginalMax caps the copy of an invalid ts kept in the note (the
// record's raw keeps all of it).
const auditTSOriginalMax = 64

func auditTSOriginal(ts any) string {
	if ts == nil {
		return ""
	}
	s := fmt.Sprint(ts)
	if len(s) <= auditTSOriginalMax {
		return s
	}
	cut := auditTSOriginalMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// assignment notes in n whether the host still holds o's workload.
func (c *auditIngestChecks) assignment(ctx context.Context, o *Object, n *AuditIngest) {
	k := o.TenantID + "/" + o.Workload
	a, ok := c.assign[k]
	if !ok {
		a = c.lookupAssignment(ctx, o)
		c.assign[k] = a
	}
	n.ServedByStale, n.AssignedTo = a.ServedByStale, a.AssignedTo
}

// lookupAssignment reads the workload's newest deployment: the host is
// assigned the workload while that deployment is its own and not stopped.
// Otherwise it lost the assignment when that deployment was created (a
// deploy elsewhere superseded its own) or stopped (its own was undeployed);
// its records are stale AuditTSPast after that, the time its last ones may
// still be in flight. A lookup that fails notes nothing: the record passed
// the checks that refuse, and the note is the lenient part.
func (c *auditIngestChecks) lookupAssignment(ctx context.Context, o *Object) AuditIngest {
	d, err := c.m.latestDeployment(ctx, o.TenantID, o.Workload) // containers.go
	if err != nil {
		return AuditIngest{}
	}
	var lostAt int64 // unix ms, store clock
	switch {
	case d.HostID == c.hostID && d.StoppedAt == 0:
		return AuditIngest{}
	case d.HostID == c.hostID:
		lostAt = d.StoppedAt
	default:
		lostAt = d.CreatedAt
	}
	if c.now.Sub(time.UnixMilli(lostAt)) <= AuditTSPast {
		return AuditIngest{}
	}
	a := AuditIngest{ServedByStale: true}
	if d.HostID != c.hostID && d.StoppedAt == 0 {
		a.AssignedTo = d.HostID
	}
	return a
}

// auditIngestColumn is the audit.ingest column value for n (migration
// 202612132100_audit_ingest): "" when there is nothing to note.
func auditIngestColumn(n *AuditIngest) string {
	if n == nil || *n == (AuditIngest{}) {
		return ""
	}
	b, err := json.Marshal(n)
	if err != nil {
		return ""
	}
	return string(b)
}

// auditIngestFromColumn is the inverse of auditIngestColumn.
func auditIngestFromColumn(col string) *AuditIngest {
	if col == "" {
		return nil
	}
	var n AuditIngest
	if json.Unmarshal([]byte(col), &n) != nil || n == (AuditIngest{}) {
		return nil
	}
	return &n
}
