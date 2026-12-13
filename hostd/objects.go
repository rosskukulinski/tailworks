package hostd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
)

const (
	statusPending = "pending"
	statusReady   = "ready"
	statusFailed  = "failed"
	statusKilled  = "killed"
)

// object is one tailnet identity hosted here: a workload entry node
// (Class == "") or a Durable Object instance.
type object struct {
	// V is the objects.json record version (ADR-041 §4):
	// 0 = written before versioning (the same layout as 1).
	V        int      `json:"v"`
	ID       string   `json:"id"` // mgmt object ID
	NetdID   string   `json:"netdID"`
	TenantID string   `json:"tenantID"`
	Workload string   `json:"workload"`
	Class    string   `json:"class,omitempty"`
	Name     string   `json:"name"`
	Hostname string   `json:"hostname"`
	Tags     []string `json:"tags"`
	Parent   string   `json:"parent,omitempty"`
	// ActingFor is the principal the object was created for (audit).
	ActingFor string    `json:"actingFor,omitempty"`
	Status    string    `json:"status"`
	NodeID    string    `json:"nodeID,omitempty"`
	MagicDNS  string    `json:"magicDNS,omitempty"`
	IP        string    `json:"ip,omitempty"`
	Err       string    `json:"error,omitempty"`
	Wakes     int       `json:"wakes"`
	Created   time.Time `json:"created"`

	live      bool          // node created in the netd registry (this process)
	reserved  bool          // a pool node offered to a create in flight (poolnodes.go)
	readyCh   chan struct{} // closed on ready/failed/killed
	joinFails int           // consecutive bootstrap failures (retryNode)

	// kill is the state of killLocal's run for this object (kill.go).
	kill *killRun

	// nodeGen counts node starts (startNodeLocked); an awaitNode whose
	// start was superseded leaves the object alone (nodestart.go).
	nodeGen uint64

	// report is mgmt's answer to the node's ready reports; egress waits
	// for it (egressgate.go, #331).
	report readyReport

	// reconfirmedFor is the deployment for which mgmt last confirmed this
	// object before a restart (objectreconfirm.go, #593).
	reconfirmedFor string
}

// key is the local lookup key: tenant|workload|class|name.
func (o *object) key() string { return objKey(o.TenantID, o.Workload, o.Class, o.Name) }

func objKey(tenantID, workload, class, name string) string {
	return tenantID + "|" + workload + "|" + class + "|" + name
}

func (o *object) terminal() bool { return o.Status == statusKilled }

type createCall struct {
	done chan struct{}
	o    *object
	err  error
}

// apiError is a typed error for the local APIs.
type apiError struct {
	Code   string
	Detail string
	Extra  map[string]any
}

func (e *apiError) Error() string { return e.Code + ": " + e.Detail }

func asAPIError(err error) *apiError {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae
	}
	if me, ok := mgmtapi.AsError(err); ok {
		x := map[string]any{}
		if len(me.Missing) > 0 {
			x["missing"] = me.Missing
		}
		if me.Snippet != "" {
			x["snippet"] = me.Snippet
		}
		return &apiError{Code: me.Code, Detail: me.Message, Extra: x}
	}
	if ne, ok := netd.AsError(err); ok {
		return &apiError{Code: ne.Code, Detail: ne.Detail}
	}
	return &apiError{Code: "hostd_unavailable", Detail: netd.Redact(err.Error())}
}

var invalidLabel = regexp.MustCompile(`[^a-z0-9-]+`)

// label sanitizes s into a DNS label fragment.
func label(s string) string {
	s = invalidLabel.ReplaceAllString(strings.ToLower(s), "-")
	return strings.Trim(regexp.MustCompile(`-+`).ReplaceAllString(s, "-"), "-")
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:2])
}

// hostnameFor is "<prefix><workload>" for the workload node and
// "<prefix><workload>-<class>-<name>" for an object (lowercased, sanitized,
// ≤ 63 chars; a short hash is appended when sanitizing lost information).
func (h *Host) hostnameFor(workload, class, name string) string {
	raw := workload
	if class != "" {
		raw = workload + "-" + class + "-" + name
	}
	l := label(raw)
	exact := class == "" || (label(name) == name)
	hn := label(h.cfg.HostnamePrefix + l)
	if !exact || len(hn) > 63 {
		suf := "-" + shortHash(raw)
		if len(hn) > 63-len(suf) {
			hn = strings.TrimRight(hn[:63-len(suf)], "-")
		}
		hn += suf
	}
	return hn
}

// netdIDFor maps a mgmt object ID to a netd object ID (a DNS label).
func netdIDFor(id string) string {
	l := label(id)
	if l == "" || len(l) > 63 || l != strings.ToLower(id) {
		return "o" + shortHash(id) + "-" + func() string {
			if len(l) > 50 {
				return l[:50]
			}
			return l
		}()
	}
	return l
}

// ensure returns the object for (workload, class, name), creating it via
// mgmt and starting its node (async) on first use. class "" is the
// workload entry node. parent/caps/ttl apply to spawns.
func (h *Host) ensure(ctx context.Context, w *workload, class, name string, parent *object, caps json.RawMessage, ttl string, actingFor ...string) (*object, error) {
	if class == PoolClass || class == mgmtapi.WorkloadNamespace {
		// Reserved: tenant code must never create or act as a pool node
		// (it would hold the identity a later object is given).
		return nil, &apiError{Code: "bad_request", Detail: "class " + class + " is reserved"}
	}
	if e := nodelessClass(w, class); e != nil { // nodeless.go
		return nil, e
	}
	key := objKey(w.tenantID, w.name, class, name)
	pubOK := false
	for {
		h.mu.Lock()
		if o := h.byKey[key]; o != nil && h.creating[key] == nil {
			if !o.live && !o.terminal() && w.isActive() {
				if c := h.reconfirmDueLocked(w, o, key); c != nil { // objectreconfirm.go: ask mgmt first (#593)
					h.mu.Unlock()
					af := ""
					if len(actingFor) > 0 {
						af = actingFor[0]
					}
					return h.reconfirm(ctx, c, key, w, o, class, name, parent, caps, ttl, af)
				}
				// o is known only under h.mu: a linger of its node ends in Create (lingerend.go).
				h.startNodeLocked(o)
			}
			h.mu.Unlock()
			return o, nil
		}
		if c := h.creating[key]; c != nil {
			h.mu.Unlock()
			select {
			case <-c.done:
				if c.err != nil {
					return nil, c.err
				}
				continue
			case <-ctx.Done():
				return nil, &apiError{Code: "identity_pending", Detail: "object creation still in progress"}
			}
		}
		if e := badObjectName(class, name); e != nil { // objname.go
			h.mu.Unlock()
			return nil, e
		}
		if needsAdmission(class, parent) && !pubOK && !h.takeAdmissionLocked(key) {
			h.mu.Unlock()
			if !h.pubCreates.has(w.tenantID, w.name, class, name) {
				return nil, &apiError{Code: "create_not_admitted", Detail: "object " + class + "/" + name + " does not exist and no request admitted its creation: " +
					"a tailnet request reaches new objects through the env tailworks hands the handler (not a raw or cached binding), and a public request only through public.create"}
			}
			pubOK = true // a publicly created name (ADR-029 D5)
			continue
		}
		c := &createCall{done: make(chan struct{})}
		h.creating[key] = c
		h.mu.Unlock()

		af := ""
		if len(actingFor) > 0 {
			af = actingFor[0]
		}
		o, err := h.create(ctx, w, class, name, parent, caps, ttl, af)
		h.mu.Lock()
		delete(h.creating, key)
		c.o, c.err = o, err
		close(c.done)
		h.mu.Unlock()
		return o, err
	}
}

func (h *Host) create(ctx context.Context, w *workload, class, name string, parent *object, caps json.RawMessage, ttl, actingFor string) (*object, error) {
	gateDone, gateErr := h.gateCreate() // teardown.go
	if gateErr != nil {
		return nil, gateErr
	}
	defer gateDone()
	// deploy sets w.tenant under w.mu from another syncAssignments goroutine.
	w.mu.Lock()
	deployed := w.tenant != nil
	w.mu.Unlock()
	if !deployed {
		return nil, &apiError{Code: "upstream_unavailable", Detail: "workload " + w.name + " is not deployed"}
	}
	hn := h.hostnameFor(w.name, class, name)
	if actingFor == "" && parent != nil {
		actingFor = parent.ActingFor // a sub-agent acts for its root's principal
	}
	req := mgmtapi.CreateObjectRequest{TenantID: w.tenantID, Workload: w.name, Namespace: mgmtapi.Namespace(w.name, class), ObjectName: name,
		Caps: caps, TTL: ttl, Hostname: hn, ActingFor: actingFor, Epoch: w.epochNow()}
	if parent != nil {
		req.Parent = &mgmtapi.ObjectRef{ObjectID: parent.ID}
	}
	// A pre-joined node of this class, if one is idle (ADR-031): mgmt takes
	// it only for a new, non-ephemeral object of exactly its tags.
	var pool *object
	pooled := parent == nil && ttl == "" && poolable(class)
	if pooled {
		h.mu.Lock()
		pool = h.takePoolLocked(w.tenantID, w.name, class)
		h.mu.Unlock()
		if pool != nil {
			req.PoolObjectID = pool.ID
		}
	}
	release := func() {
		if pool != nil {
			h.mu.Lock()
			pool.reserved = false
			h.mu.Unlock()
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := h.mgmt.CreateObject(cctx, req)
	if err != nil {
		release()
		return nil, err
	}
	if pooled {
		// Only a create mgmt accepted is demand: a refused one (an
		// undeclared class) must not start a pool refill mgmt refuses too.
		defer h.noteDemand(w.tenantID, w.name, class)
	}
	if pool != nil && resp.Status != mgmtapi.StatusAssigned {
		release() // mgmt minted instead (an existing object, or the node didn't qualify)
		pool = nil
	}
	if resp.Hostname != "" && resp.Hostname != hn {
		// mgmt names the node (M2: the object ID); keep the host's prefix
		// (per-run test names, ttest-*/tw-*).
		hn = h.prefixedHostname(resp.Hostname) // entryname.go
	}
	o := &object{ID: resp.ObjectID, NetdID: netdIDFor(resp.ObjectID), TenantID: w.tenantID, Workload: w.name,
		Class: class, Name: name, Hostname: hn, Tags: resp.Tags, Status: statusPending, Created: time.Now(), ActingFor: actingFor,
		readyCh: make(chan struct{})}
	if parent != nil {
		o.Parent = parent.ID
	}
	if pool != nil {
		// Assigned: the object takes over the pool node's netd node (and its
		// state dir) under its own mgmt ID; the pool entry goes.
		o.NetdID, o.live = pool.NetdID, true
		h.mu.Lock()
		h.forgetLocked(pool)
		h.objects[o.ID] = o
		h.byNetd[o.NetdID] = o
		h.byKey[o.key()] = o
		h.mu.Unlock()
		h.saveObjects()
		h.log.Info("object created on a pre-joined node", "object", o.ID, "class", class, "name", name, "hostname", hn, "pool", pool.ID)
		go h.assignNode(o, pool.ID)
		return o, nil
	}
	// An old node of this ID that a kill keeps up closes here, not under
	// h.mu in Create (lingerend.go, #1111). An existing object on a pool
	// node has the pool node's ID, known only under h.mu: Create ends that.
	h.endLinger(w.tenantID, o.NetdID)
	h.mu.Lock()
	if old := h.objects[o.ID]; old != nil && old.terminal() && resp.Status == statusPending {
		// A killed tombstone of the same identity, and mgmt made a new
		// object (the old one was purged): forget the tombstone.
		h.forgetLocked(old)
	}
	if old := h.objects[o.ID]; old != nil { // mgmt returned an existing object
		if old.TenantID != w.tenantID || old.Workload != w.name || old.Class != class || old.Name != name {
			// mgmt scopes identity by (tenant, workload, class, name) (M7),
			// so this is an invariant violation (an old or buggy mgmt).
			// Sharing the object would hand one app another's node
			// identity: fail closed.
			h.mu.Unlock()
			h.log.Error("identity invariant violated: mgmt returned another identity's object", "object", o.ID,
				"want", objKey(w.tenantID, w.name, class, name), "have", old.key())
			return nil, &apiError{Code: "namespace_conflict", Detail: fmt.Sprintf(
				"mgmt returned object %s for %s/%s of workload %s, but it is %s/%s of workload %s (tenant %s): refusing to share a node identity",
				o.ID, class, name, w.name, old.Class, old.Name, old.Workload, old.TenantID)}
		}
		h.byKey[o.key()] = old
		if !old.live && !old.terminal() {
			h.startNodeLocked(old)
		}
		h.mu.Unlock()
		return old, nil
	}
	h.objects[o.ID] = o
	h.byNetd[o.NetdID] = o
	h.byKey[o.key()] = o
	h.startNodeLocked(o)
	h.mu.Unlock()
	h.saveObjects()
	if parent != nil {
		h.audit.add(mgmtapi.AuditRecord{ObjectID: o.ID, Kind: "spawn", Detail: mgmtapi.Note("by " + parent.ID + " caps " + string(caps)), TraceID: newTraceID()})
	}
	h.log.Info("object created", "object", o.ID, "class", class, "name", name, "hostname", hn, "acting_for", actingFor)
	return o, nil
}

// startNodeLocked creates the object's node in its tenant's netd registry
// (async join; rejoins from saved state if any). h.mu must be held.
func (h *Host) startNodeLocked(o *object) {
	t := h.tenants[o.TenantID]
	if t == nil || o.live {
		return
	}
	if o.readyCh == nil {
		o.readyCh = make(chan struct{})
	}
	eph := h.cfg.Ephemeral
	opts := netd.ObjectOptions{Hostname: o.Hostname, Tags: o.Tags, Ephemeral: &eph}
	opts.HTTPS = h.tailnetHTTPSLocked(o) // tailnethttps.go
	if o.isPublicNode() {
		// A public node never starts without its public options (it would
		// otherwise come up as a tailnet listener): wait for applyPublic.
		if opts.Public = h.publicOptionsLocked(o.TenantID, o.Workload); opts.Public == nil {
			return
		}
		f := false
		opts.Ephemeral = &f // its name is the public URL: never an ephemeral node
	}
	no, err := t.reg.Create(o.NetdID, opts)
	if err != nil {
		o.Status, o.Err = statusFailed, err.Error()
		closeOnce(o.readyCh)
		return
	}
	o.live = true
	if o.Status != statusReady {
		o.Status = statusPending
	}
	go h.awaitNode(t, o, no, o.bumpNodeGenLocked())
}

func (h *Host) awaitNode(t *tenant, o *object, no *netd.Object, gen uint64) {
	// limits.md#node-join-after-create
	ctx, cancel := context.WithTimeout(h.ctx, 3*time.Minute)
	defer cancel()
	err := no.Ready(ctx)
	h.mu.Lock()
	if o.Status == statusKilled || o.nodeGen != gen {
		h.mu.Unlock()
		return
	}
	if err != nil {
		o.Status, o.Err, o.live = statusFailed, netd.Redact(err.Error()), false
		ch := o.readyCh
		o.readyCh = make(chan struct{}) // a later ensure may retry
		o.joinFails++
		fails, errMsg := o.joinFails, o.Err
		h.mu.Unlock()
		closeOnce(ch)
		h.log.Warn("object node failed", "object", o.ID, "err", errMsg, "attempt", fails)
		h.retryNode(o, fails)
		return
	}
	o.joinFails = 0
	info := no.Info()
	o.NodeID, o.MagicDNS, o.Status, o.Err = info.NodeID, strings.TrimSuffix(info.DNSName, "."), statusReady, ""
	if len(info.IPs) > 0 {
		o.IP = info.IPs[0]
	}
	nameTaken := false
	if o.isPublicNode() {
		// ADR-029 D6: the public URL is <workload>.<tailnet>.ts.net. If
		// MagicDNS de-duplicated the name (another device holds it), never
		// publish a different URL: close the listener and report it.
		if label, _, _ := strings.Cut(o.MagicDNS, "."); label != "" && label != o.Hostname {
			nameTaken = true
			o.Err = "public_name_taken: the public node joined as " + o.MagicDNS + ", not " + o.Hostname +
				": another device already uses that name (delete it, or rename the workload); its Funnel listener stays closed"
		}
	}
	ch := o.readyCh
	magicDNS, ip, errMsg := o.MagicDNS, o.IP, o.Err // read under h.mu: a later start may rewrite them
	h.mu.Unlock()
	if nameTaken {
		if err := t.reg.SetPublicEnabled(o.NetdID, false); err != nil {
			h.log.Warn("public node: closing listener after a name clash failed", "object", o.ID, "err", netd.RedactError(err))
		}
		h.log.Error("public node name taken; public ingress stays closed", "object", o.ID, "want", o.Hostname, "got", magicDNS)
		h.audit.add(mgmtapi.AuditRecord{ObjectID: o.ID, Kind: "deny", Code: "public_name_taken", Detail: mgmtapi.Note(errMsg), TraceID: newTraceID()})
	}
	rctx, rcancel := context.WithTimeout(h.ctx, 15*time.Second)
	var epoch int64
	if w := h.workloadOf(o); w != nil {
		epoch = w.epochNow()
	}
	req := mgmtapi.ReadyRequest{NodeID: info.NodeID, StableNodeID: info.NodeID, MagicDNS: magicDNS, Epoch: epoch}
	err = h.mgmt.Ready(rctx, o.ID, req)
	h.noteReport(o, req.StableNodeID, err) // egressgate.go (#331)
	if err != nil {
		h.log.Warn("mgmt ready failed", "object", o.ID, "err", err)
		if e, ok := mgmtapi.AsError(err); ok && e.Code == mgmtapi.CodeKilled {
			rcancel()
			closeOnce(ch)
			go h.killLocal(o.ID, "killed during join")
			return
		}
		if retryableReady(err) {
			go h.retryReady(o, req, gen) // readyretry.go (#210, #604)
		}
	}
	rcancel()
	closeOnce(ch)
	h.saveObjects()
	h.log.Info("object node ready", "object", o.ID, "hostname", o.Hostname, "ip", ip, "join_ms", info.JoinMS, "rejoined", info.Rejoined, "reminted", info.Reminted)
}

// retryNode re-joins a node whose bootstrap failed while its workload is
// still deployed, after a backoff (1, 2, 4, 8, 16 s; 5 tries). The case
// that needs it: a `tw deploy` while this host is still bringing up the
// previous deployment's nodes bumps the lease epoch, so the mint in flight
// is refused with lease_lost; nothing else would retry it and the workload
// would stay "active" with a dead entry node ("node minted" forever). The
// lease epoch is refreshed from mgmt's assignments before the retry.
func (h *Host) retryNode(o *object, fails int) {
	const maxTries = 5
	if fails > maxTries {
		return
	}
	w := h.workloadOf(o)
	if w == nil || !w.isActive() {
		return
	}
	backoff := time.Second << (fails - 1)
	time.AfterFunc(backoff, func() {
		h.refreshEpoch(w) // readyretry.go
		h.mu.Lock()
		defer h.mu.Unlock()
		if o.live || o.terminal() || o.Status == statusReady || !w.isActive() {
			return
		}
		h.log.Info("object node retry", "object", o.ID, "attempt", fails+1, "epoch", w.epochNow())
		// Only the check above says whether the node starts: a linger of
		// it ends in Create, not before (lingerend.go).
		h.startNodeLocked(o)
	})
}

// closeOnceMu makes closeOnce's check and close one step: a kill and the
// node join that it races (awaitNode) each close the object's readyCh
// outside h.mu, and two unguarded check-then-close calls panicked hostd
// with "close of closed channel".
var closeOnceMu sync.Mutex

func closeOnce(ch chan struct{}) {
	if ch == nil {
		return
	}
	closeOnceMu.Lock()
	defer closeOnceMu.Unlock()
	select {
	case <-ch:
	default:
		close(ch)
	}
}

// waitReady waits for o's node.
func (h *Host) waitReady(ctx context.Context, o *object, timeout time.Duration) error {
	h.mu.Lock()
	ch, st := o.readyCh, o.Status
	h.mu.Unlock()
	if st == statusReady {
		return nil
	}
	if st == statusKilled {
		return &apiError{Code: "killed", Detail: "object " + o.ID + " was killed"}
	}
	select {
	case <-ch:
	case <-time.After(timeout):
		return &apiError{Code: "identity_pending", Detail: fmt.Sprintf("node for %s not ready after %v", o.Hostname, timeout)}
	case <-ctx.Done():
		return &apiError{Code: "identity_pending", Detail: "cancelled while waiting for the node"}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch o.Status {
	case statusReady:
		return nil
	case statusKilled:
		return &apiError{Code: "killed", Detail: "object " + o.ID + " was killed"}
	}
	return &apiError{Code: "bootstrap_failed", Detail: "could not create node for " + o.Hostname + ": " + o.Err}
}

// killLocal is kill tier 1 on this host: RST every flow of the object's
// node (netd), keep it as a tombstone that RSTs new connections, stop the
// object in workerd, and record audit. mgmt deletes the device (tier 2).
// It returns when all of that is done, also for a caller that finds the
// kill already running (kill.go), with the in-process step's error.
func (h *Host) killLocal(objectID, reason string) error {
	h.mu.Lock()
	o := h.objects[objectID]
	if o == nil {
		h.mu.Unlock()
		return nil
	}
	if o.Status == statusKilled {
		h.mu.Unlock()
		return h.awaitKill(o, reason)
	}
	o.Status = statusKilled
	run := newKillRun()
	o.kill = run
	delete(h.byKey, o.key())
	h.dropAdmissionLocked(o) // admitkill.go (#153)
	ch := o.readyCh
	t := h.tenants[o.TenantID]
	live := o.live
	h.mu.Unlock()
	closeOnce(ch)
	if t != nil && t.certs != nil && o.NodeID != "" {
		t.certs.forget(o.NodeID) // its certificate must not be reused from cache
	}
	st := time.Now()
	if t != nil && live {
		opts := netd.KillOptions{Reason: reason, SkipDelete: true}
		if h.cfg.KillTombstone > 0 {
			opts.Tombstone = h.cfg.KillTombstone
		}
		rep, err := t.reg.Kill(context.Background(), o.NetdID, opts)
		if err == nil {
			h.log.Info("object killed (tier 1)", "object", o.ID, "flows", rep.FlowsAborted, "abort_ms", rep.AbortMS)
		}
	}
	if o.Class != "" { // admitkill.go: not only ActingFor "public" (#153)
		h.pubCreates.forget(o.TenantID, o.Workload, o.Class, o.Name)
	}
	inErr := h.killInProcess(o, reason) // kill.go
	if o.Class != "" {
		// Its container goes with it (ADR-032 D2): VMM SIGKILL, no grace.
		if h.ctr.destroy(ctrKey{o.TenantID, o.Workload, o.Class, o.Name}, "object killed: "+trimReason(reason), 0) {
			h.log.Info("object's container destroyed", "object", o.ID)
		}
	}
	h.audit.add(mgmtapi.AuditRecord{ObjectID: o.ID, Kind: "kill", Detail: mgmtapi.Note(reason), TraceID: newTraceID()})
	h.saveObjects()
	h.log.Info("object killed", "object", o.ID, "reason", reason, "ms", time.Since(st).Milliseconds())
	h.endKill(run, inErr)
	return inErr
}

// ---- persistence ----

// forgetLocked drops a terminal object from the registry (h.mu held).
func (h *Host) forgetLocked(o *object) {
	delete(h.objects, o.ID)
	if h.byNetd[o.NetdID] == o {
		delete(h.byNetd, o.NetdID)
	}
	if h.byKey[o.key()] == o {
		delete(h.byKey, o.key())
	}
}

// Purge forgets every killed object (tw down --purge), removes its saved
// node state (its device is gone; a kill's tombstone would otherwise keep
// the state dir until it expires, and a redeploy of the same identity would
// re-mint instead of joining fresh), and saves objects.json without them.
// Returns the forgotten IDs.
func (h *Host) Purge() []string {
	h.mu.Lock()
	ids := []string{}
	var gone []*object
	for _, o := range h.objects {
		if o.terminal() {
			h.forgetLocked(o)
			ids = append(ids, o.ID)
			gone = append(gone, o)
		}
	}
	tenants := map[string]*tenant{}
	for _, o := range gone {
		tenants[o.TenantID] = h.tenants[o.TenantID]
	}
	h.mu.Unlock()
	for _, o := range gone {
		if t := tenants[o.TenantID]; t != nil && t.reg != nil {
			if err := t.reg.RemoveState(o.NetdID); err != nil {
				h.log.Warn("purge: node state kept", "object", o.ID, "err", err)
			}
		}
	}
	h.saveObjects()
	return ids
}

// objectsVersion is the objects.json record version this hostd writes.
const objectsVersion = 1

// decodeObjects parses objects.json, refusing records newer than this
// hostd knows.
func decodeObjects(b []byte) ([]*object, error) {
	var list []*object
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("hostd: objects.json: %w", err)
	}
	for _, o := range list {
		if o.V > objectsVersion {
			return nil, fmt.Errorf("hostd: objects.json record v%d was written by a newer tailworks (this one reads up to v%d); upgrade tw-hostd", o.V, objectsVersion)
		}
	}
	return list, nil
}

func (h *Host) objectsPath() string { return filepath.Join(h.cfg.DataDir, "objects.json") }

func (h *Host) loadObjects() error {
	b, err := os.ReadFile(h.objectsPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	list, err := decodeObjects(b)
	if err != nil {
		return err
	}
	for _, o := range list {
		o.readyCh = make(chan struct{})
		if o.Status == statusKilled {
			closeOnce(o.readyCh)
		} else {
			o.Status = statusPending // until the node rejoins
			h.byKey[o.key()] = o
		}
		h.objects[o.ID] = o
		h.byNetd[o.NetdID] = o
	}
	return nil
}

func (h *Host) saveObjects() {
	h.mu.Lock()
	list := make([]*object, 0, len(h.objects))
	for _, o := range h.objects {
		c := *o
		c.V = objectsVersion
		list = append(list, &c)
	}
	h.mu.Unlock()
	b, _ := json.MarshalIndent(list, "", " ")
	tmp := h.objectsPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		os.Rename(tmp, h.objectsPath())
	}
}

// objectsOf returns the workload's objects.
func (h *Host) objectsOf(tenantID, workload string) []*object {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []*object
	for _, o := range h.objects {
		if o.TenantID == tenantID && o.Workload == workload {
			out = append(out, o)
		}
	}
	return out
}

// isDescendant reports whether o descends from anc (local lineage).
func (h *Host) isDescendant(o, anc *object) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for p := o.Parent; p != ""; {
		if p == anc.ID {
			return true
		}
		po := h.objects[p]
		if po == nil {
			return false
		}
		p = po.Parent
	}
	return false
}

func (h *Host) workloadOf(o *object) *workload {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.workloads[o.TenantID+"/"+o.Workload]
}
