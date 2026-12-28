package hostd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// lingerEnv is a host whose tenant tn has a real netd registry on a local
// testcontrol, with workload tn/app active. Its mgmt answers every
// CreateObject with a new object of ID objectID (as mgmt does once it has
// purged a killed object: the ID is deterministic) and accepts ready
// reports. created gets a value as each CreateObject is answered.
type lingerEnv struct {
	h       *Host
	w       *workload
	reg     *netd.Registry
	ctl     *nettest.Control
	dir     string // short (/tmp), as netd's tests use
	created chan struct{}
}

func lingerHost(t *testing.T, objectID string, mod func(*Config)) *lingerEnv {
	t.Helper()
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	created := make(chan struct{}, 4)
	mg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/objects":
			w.WriteHeader(202)
			fmt.Fprintf(w, `{"objectID":%q,"status":"pending","hostname":"app"}`, objectID)
			select {
			case created <- struct{}{}:
			default:
			}
		case r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/v1/objects/"):
			w.Write([]byte(`{}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"code":"not_found","message":"test mgmt"}`))
		}
	}))
	t.Cleanup(mg.Close)
	dir, err := os.MkdirTemp("/tmp", "tw-linger-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cfg := Config{HostID: "h", Mgmt: &mgmtapi.Client{Base: mg.URL}, DataDir: filepath.Join(dir, "data"), WorkerdBin: "/bin/true"}
	if mod != nil {
		mod(&cfg)
	}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.ctx, h.cancel = context.WithCancel(context.Background()) // Start's, without its loops
	reg, err := netd.New(netd.Config{ControlURL: ctl.URL, StateRoot: filepath.Join(dir, "nodes"), Keys: netd.StaticKey(nettest.DummyKey),
		Upstream: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })})
	if err != nil {
		t.Fatal(err)
	}
	tn := &tenant{id: "tn", reg: reg}
	w := &workload{h: h, tenantID: "tn", name: "app", status: "active", deploymentID: "dp_1", tenant: tn}
	h.mu.Lock()
	h.tenants[tn.id] = tn
	h.workloads["tn/app"] = w
	h.mu.Unlock()
	t.Cleanup(func() { h.Close() }) // closes reg
	return &lingerEnv{h: h, w: w, reg: reg, ctl: ctl, dir: dir, created: created}
}

// entry creates the workload's entry node and waits until it is ready.
func (e *lingerEnv) entry(t *testing.T) *object {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	o, err := e.h.ensure(ctx, e.w, "", "app", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	<-e.created
	if err := e.h.waitReady(ctx, o, time.Minute); err != nil {
		t.Fatal(err)
	}
	return o
}

// TestTombstoneEndsOutsideHostLock (#1111): an object killed with a
// tombstone is created again here within the tombstone window (#364): mgmt
// purged it and makes it anew under the same ID, as a deploy right after
// `tw undeploy` does. netd's Create of that ID closes the old node first,
// and create used to run it under h.mu (startNodeLocked), so every hostd
// path that takes h.mu waited out the close, about 200 ms per node. Here
// the test holds the old node's close open for hold (tsnet's Close waits
// for the node's open LocalAPI streams, and the test keeps one) while
// another goroutine keeps taking h.mu.
func TestTombstoneEndsOutsideHostLock(t *testing.T) {
	t.Parallel()
	e := lingerHost(t, "o-tomb", func(c *Config) { c.KillTombstone = time.Minute })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	old := e.entry(t)
	if err := e.h.killLocal(old.ID, "undeployed"); err != nil {
		t.Fatal(err)
	}
	no := e.reg.Get(old.NetdID)
	if no == nil || no.State() != netd.StateKilled || no.Server() == nil {
		t.Fatal("the killed object's node is not kept up by its tombstone")
	}
	lc, err := no.Server().LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	wctx, release := context.WithCancel(ctx)
	defer release()
	watch, err := lc.WatchIPNBus(wctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()

	// Another hostd path that needs h.mu, all along: the longest it waited.
	stop, probeDone := make(chan struct{}), make(chan struct{})
	var longest time.Duration // the probe's: read after probeDone
	go func() {
		defer close(probeDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			st := time.Now()
			e.h.objectsOf("tn", "app") // takes h.mu
			longest = max(longest, time.Since(st))
			time.Sleep(time.Millisecond)
		}
	}()
	stopProbe := sync.OnceFunc(func() { close(stop) })
	defer stopProbe()
	type result struct {
		o   *object
		err error
		at  time.Time
	}
	done := make(chan result, 1)
	go func() {
		o, err := e.h.ensure(ctx, e.w, "", "app", nil, nil, "")
		done <- result{o, err, time.Now()}
	}()
	select {
	case <-e.created:
	case <-time.After(time.Minute):
		t.Fatal("mgmt was not asked for the object again")
	}
	const hold = 4 * time.Second // under the 5 s tsnet's Close waits for LocalAPI streams
	time.Sleep(hold)
	released := time.Now()
	release()
	var r result
	select {
	case r = <-done:
	case <-time.After(time.Minute): // detects a failure only
		t.Fatal("the create did not return within a minute of the old node's close being let go")
	}
	stopProbe()
	<-probeDone
	if r.err != nil || r.o == nil || r.o == old || r.o.NetdID != old.NetdID {
		t.Fatalf("create again: %v; want a new object on node %s", r.err, old.NetdID)
	}
	if r.at.Before(released) {
		t.Fatal("the create returned while the test still held the old node's close: this did not test a slow close (does tsnet's Close still wait for open LocalAPI streams?)")
	}
	t.Logf("the create returned %v after the close was let go; h.mu waited at most %v", r.at.Sub(released).Round(time.Millisecond), longest.Round(time.Microsecond))
	// The bound is the behaviour under test: with the close under h.mu,
	// the probe waited about hold for it; without, under a millisecond
	// here. hold/2 leaves a loaded runner room.
	if longest > hold/2 {
		t.Errorf("another h.mu user waited %v while the old node closed (held %v): the create held h.mu over the close", longest, hold)
	}
	if err := e.h.waitReady(ctx, r.o, time.Minute); err != nil {
		t.Fatalf("the new node: %v", err)
	}
}

// TestDropStaleObjectResetsCallerAfterLostRST (#1111): dropStaleObject
// kills the live node of an object mgmt no longer has (#593). As in the
// fence before #1101 (TestFenceResetsCallerAfterLostRST), each flow got
// one RST, at the abort, and the node closed KillFlushDelay (50 ms) later:
// a caller whose RST left late or was lost kept its socket open until its
// own TCP timeout. The node now lingers (fenceLinger) and answers the
// caller's next segment with another RST. Here the client loses every RST
// from the node for lose. Without the linger the connection was never
// reset.
func TestDropStaleObjectResetsCallerAfterLostRST(t *testing.T) {
	t.Parallel()
	e := lingerHost(t, "o-stale", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	o := e.entry(t)
	ip := e.reg.Get(o.NetdID).IPv4().String()
	client, err := nettest.NewNode(ctx, e.ctl.URL, nettest.DummyKey, "ttest-client", filepath.Join(e.dir, "client"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if err := client.WaitPeers(ctx, ip); err != nil {
		t.Fatal(err)
	}
	if err := client.WarmPath(ctx, ip+":80"); err != nil { // else its first retransmission can come after fenceLinger
		t.Fatal(err)
	}
	// An open flow: a kept-alive connection, after one request.
	c, err := client.Dial(ctx, "tcp", ip+":80")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: app\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	const lose = 500 * time.Millisecond
	dropped := client.LoseRSTs(netip.MustParseAddr(ip), lose)
	killed := time.Now()
	e.h.dropStaleObject(o)
	// The caller keeps writing (a request on its kept-alive connection):
	// each segment is one a node that is still up answers with a RST.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := c.Write([]byte("x")); err != nil {
				return
			}
		}
	}()
	// Not a bound under test: with the linger the reset comes about lose
	// after the kill; without it, never.
	c.SetReadDeadline(time.Now().Add(30 * time.Second))
	if _, err := br.ReadByte(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("the open connection to the stale object's node was not reset within 30 s (%d RSTs from it lost): %v", dropped(), err)
	}
	t.Logf("reset %v after the kill; %d RSTs from the node lost", time.Since(killed).Round(time.Millisecond), dropped())
	if dropped() == 0 {
		t.Fatal("no RST from the node was lost: this did not test a lost RST")
	}
}

// TestDropStaleObjectLeavesNewerNodeOfSameID (#1111): old was killed during
// its own reconfirm and mgmt made the identity again under the same ID, so
// create replaced old with a newer object on the same node ID. killLocal
// leaves old.live set, so dropStaleObject(old) took its live branch: it
// killed the newer object's node by that ID and removed its state dir. It
// must not call netd for a node ID another object owns.
func TestDropStaleObjectLeavesNewerNodeOfSameID(t *testing.T) {
	t.Parallel()
	e := lingerHost(t, "o-same", func(c *Config) { c.KillTombstone = time.Minute })
	old := e.entry(t)
	if err := e.h.killLocal(old.ID, "undeployed"); err != nil {
		t.Fatal(err)
	}
	e.h.mu.Lock()
	live, terminal := old.live, old.terminal()
	e.h.mu.Unlock()
	if !live || !terminal {
		t.Fatalf("after killLocal old is live=%v terminal=%v: this needs the stale object killLocal leaves (live and killed)", live, terminal)
	}
	newer := e.entry(t) // mgmt answers with the same ID: create replaces old
	e.h.mu.Lock()
	replaced := newer != old && newer.NetdID == old.NetdID && e.h.objects[old.ID] == newer && e.h.byNetd[old.NetdID] == newer
	e.h.mu.Unlock()
	if !replaced {
		t.Fatal("create did not replace old with a newer object on the same ID and node ID")
	}
	no := e.reg.Get(newer.NetdID)
	dir := filepath.Join(e.dir, "nodes", newer.NetdID)
	if no == nil || no.State() != netd.StateReady {
		t.Fatal("the newer object's node is not ready")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the newer object's state dir: %v", err)
	}

	e.h.dropStaleObject(old)
	if got := e.reg.Get(newer.NetdID); got != no || no.State() != netd.StateReady {
		t.Fatalf("dropStaleObject(old) reached the newer object's node: %s", no.State())
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("dropStaleObject(old) removed the newer object's state dir: %v", err)
	}
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	if !newer.live || e.h.objects[newer.ID] != newer || e.h.byNetd[newer.NetdID] != newer {
		t.Fatal("dropStaleObject(old) changed the newer object")
	}
}
