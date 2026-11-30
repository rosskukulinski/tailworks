//go:build e2edataplane

package dataplane

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/e2e/cliflow"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// TestRedeployAfterUndeploy: a stateful workload that once ran on a host,
// moved away, was undeployed and is deployed again onto that host comes up
// (its entry node gets ready). Found by the routing loop (#422,
// revoke-binding): the host rejoined the node from its saved state, whose
// object mgmt had purged at the undeploy, and the endpoint stayed pending.
func TestRedeployAfterUndeploy(t *testing.T) {
	rc, step := redeployCluster(t)
	step("deploy", "h1", false)
	step("move to h2", "h2", true)
	d := step("move back to h1", "h1", true)
	redeployUndeploy(t, rc, d)
	// h2 still has the node's saved state from its time there.
	step("deploy again, onto h2", "h2", false)
}

// TestRedeployAfterUndeployDONode: as TestRedeployAfterUndeploy, with a
// Durable Object class node (Pin "p") held on h2 from before the undeploy.
// mgmt purged that object at the undeploy too; the deploy onto h2 again
// rejoins the workload's saved objects, and must re-confirm the Pin node
// with mgmt instead of restarting the stale one, whose ready report got
// not_found (#684). Done when mgmt has Pin "p" ready again, with no request
// to it after the redeploy (only h2 serves rt-b then).
func TestRedeployAfterUndeployDONode(t *testing.T) {
	rc, step := redeployCluster(t)
	c := rc.cluster
	cli, err := nettest.NewNode(context.Background(), c.ctl.URL, nettest.DummyKey, "rd-cli", filepath.Join(c.work, "rd-cli"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	hc := cli.HTTPClient(10 * time.Second)

	step("deploy", "h1", false)
	d := step("move to h2", "h2", true)
	var pin redeployPin
	deadline := time.Now().Add(90 * time.Second)
	for {
		st, err := getJSON(hc, "http://"+d.Endpoint.MagicDNS+"/_tw/o/Pin/p/", &pin)
		if err == nil && st == 200 && pin.OK {
			break
		}
		if time.Now().After(deadline) {
			c.dumpLogs()
			t.Fatalf("GET /_tw/o/Pin/p/ on h2: %d %v", st, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	before := redeployWaitPin(t, c)
	t.Logf("Pin p on h2: %s", before.ObjectID)
	d = step("move back to h1", "h1", true)
	redeployUndeploy(t, rc, d)
	// h2 still has the Pin node's saved state from its time there.
	step("deploy again, onto h2", "h2", false)
	after := redeployWaitPin(t, c)
	t.Logf("Pin p on h2 after the redeploy: %s (%s)", after.ObjectID, after.Status)
}

type redeployPin struct {
	OK bool `json:"ok"`
}

// redeployObj is an object as mgmt lists it.
type redeployObj struct {
	ObjectID   string `json:"objectID"`
	Namespace  string `json:"namespace"`
	ObjectName string `json:"objectName"`
	Workload   string `json:"workload"`
	Status     string `json:"status"`
}

// redeployCluster starts mgmt and hosts h1, h2 with the routing loop's
// Worker B (rt-b, stateful), and returns step, which moves rt-b.
func redeployCluster(t *testing.T) (*rcluster, func(what, host string, live bool) deployment) {
	t.Helper()
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	if !hostdtest.HasNode() {
		t.Skip("node not available (needed to bundle the app)")
	}
	work, err := hostdtest.ShortDir("tw-rd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })
	rdir := t.TempDir()
	pids, err := os.Create(filepath.Join(rdir, "pids"))
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	c := &cluster{t: t, bin: cliflow.BuildBinaries(t), dir: rdir, work: work, ctl: ctl, tsURL: fakeTS(t).URL,
		sock: filepath.Join(work, "mgmt.sock"), workerd: wd, hosts: []string{"h1", "h2"},
		proxies: map[string]*sockProxy{}, pids: pids, procs: map[string]*proc{}, stopped: map[string]bool{}}
	t.Cleanup(c.stopAll)
	c.hc = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", c.sock)
	}}}
	keyFile := filepath.Join(work, "api.env")
	cliflow.WriteFakeOAuthFile(t, keyFile)
	c.startMgmt(true)
	var tn struct{ TenantID string }
	c.must("POST", "/v1/tenants", map[string]any{"tailnet": nettest.MagicDNSDomain, "controlURL": ctl.URL, "mintMode": "oauth", "oauthClientFile": keyFile}, &tn)
	c.tenantID = tn.TenantID
	for _, id := range c.hosts {
		c.proxies[id] = startProxy(t, filepath.Join(work, id+"-mgmt.sock"), c.sock)
		c.startHost(id)
	}
	c.waitHostsLive(c.hosts...)
	app, _ := filepath.Abs(filepath.Join("testdata", "routing", "b"))
	files, err := hostdtest.Build(app, map[string]string{"VER": "b1"})
	if err != nil {
		t.Fatal(err)
	}
	rc := &rcluster{cluster: c, tgs: map[string]*target{"rt-b": {seen: map[string]string{}}}}
	bundle := base64.StdEncoding.EncodeToString(hostdtest.MustTar(files))
	step := func(what, host string, live bool) deployment {
		t.Helper()
		d, how, err := rc.moveW("rt-b", bundle, host, live, 60*time.Second)
		if err != nil {
			c.dumpLogs()
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("%s: on %s at epoch %d (%s)", what, d.Host, d.Epoch, how)
		return d
	}
	return rc, step
}

func redeployUndeploy(t *testing.T, rc *rcluster, d deployment) {
	t.Helper()
	if st, b, err := rc.try("DELETE", "/v1/deployments/"+d.DeploymentID+"?reason=test", nil, nil); err != nil || st/100 != 2 {
		t.Fatalf("undeploy: %d %s %v", st, b, err)
	}
}

// redeployWaitPin waits for mgmt to list rt-b's Pin "p" ready, and returns
// it. (Object IDs are derived from the identity, so the object mgmt makes
// again after a purge has the old one's ID.)
func redeployWaitPin(t *testing.T, c *cluster) redeployObj {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var seen []redeployObj
	for {
		var pg struct{ Items []redeployObj }
		st, b, err := c.try("GET", "/v1/objects?tenant="+c.tenantID+"&limit=500", nil, &pg)
		if err == nil && st != 200 {
			err = fmt.Errorf("list objects: %d %s", st, b)
		}
		seen = seen[:0]
		for _, o := range pg.Items {
			if o.Workload == "rt-b" && o.Namespace == "Pin" && o.ObjectName == "p" {
				seen = append(seen, o)
				if o.Status == "ready" {
					return o
				}
			}
		}
		if time.Now().After(deadline) {
			c.dumpLogs()
			t.Fatalf("mgmt has no ready Pin p (err %v); rt-b's Pin p objects: %+v", err, seen)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
