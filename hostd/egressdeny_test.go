package hostd_test

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd"
)

// TestInternetFlowCap (issue #914; ADR-049/ADR-052 amendment of
// 2026-12-13): the per-workload cap on new internet flows, end to end
// through real workerd, hostd and netd. With the host's cap at 1 flow a
// second (bursts of 5), a flood of sockets from one workload is admitted
// up to the burst, plus what the refill adds while it runs, and the rest
// is refused with internet_flow_limit (typed for ctx.tailnet.connect()).
// Another workload has its own bucket. The refusals are not one deny
// record each: the flood is one record, written when the episode ends
// (the bucket is full again), with the count in its note.
func TestInternetFlowCap(t *testing.T) {
	t.Parallel()
	const rate, burst = 1, 5 // hostd's -internet-flow-rate, and netd.InternetFlowBurstFactor times it
	s := startTCPInternetSuite(t, rate)
	e := s.e
	deploy := func(workload string) hostd.ObjectStatus {
		t.Helper()
		files, err := hostdtest.Build(hostdtest.Fixture("compat"), nil)
		if err != nil {
			t.Fatal(err)
		}
		files["tailworks.jsonc"] = []byte(`{"name": "` + workload + `", "tailnet": {"tags": ["tag:ttest"], "egress": {"tcp": true}}}`)
		wl := e.WaitActive(workload, e.DeployFiles(files, workload), 60*time.Second)
		s.waitPeer(wl.IP)
		return wl
	}
	flood, other := deploy("tcp-flowcap"), deploy("tcp-flowcap-other")
	const facet = "/_tw/o/Facet/i1"

	// The flood: concurrent sockets, so the refill can't keep up. The
	// bound on what is admitted is the behaviour under test: the burst plus
	// one flow per second of the flood's own duration.
	const n = 16
	codes := make([]int, n)
	results := make([]map[string]any, n)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range n {
		wg.Add(1)
		go func() { // s.tcpDial's t.Fatalf belongs on the test goroutine
			defer wg.Done()
			codes[i], results[i] = s.getJSON("http://" + flood.IP + facet + "/connect?" + url.Values{"host": {"tcp.example.com"}, "port": {"5432"}, "via": {"tailnet"}}.Encode())
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	admitted, refused := 0, 0
	for i, r := range results {
		switch {
		case codes[i] != 200:
			t.Fatalf("socket %d: %d %v", i+1, codes[i], r)
		case r["ok"] == true:
			admitted++
		case r["code"] == netd.CodeInternetFlowLimit:
			refused++
			if !strings.Contains(fmt.Sprint(r["error"]), "-internet-flow-rate") {
				t.Errorf("socket %d: the refusal should say how to raise the cap: %v", i+1, r)
			}
		default:
			t.Fatalf("socket %d: %v", i+1, r)
		}
	}
	if most := burst + int(elapsed.Seconds()*rate) + 1; admitted < burst || admitted > most {
		t.Fatalf("admitted %d of %d sockets in %v; want the burst (%d) and at most %d", admitted, n, elapsed, burst, most)
	}
	if refused == 0 {
		t.Skipf("the flood took %v, long enough for the refill to admit all %d sockets; nothing to roll up", elapsed, n)
	}
	t.Logf("flood: %d admitted, %d refused (internet_flow_limit) in %v", admitted, refused, elapsed)

	// Another workload draws on its own bucket.
	if r := s.tcpDial(t, other, facet, "tcp.example.com", "5432", "tailnet"); r["ok"] != true {
		t.Fatalf("another workload's socket during the flood: %v", r)
	}

	// The episode ends once the bucket is full again (burst/rate seconds
	// with no new flow): the next flow is admitted and closes it. The
	// registry's sweep would close it too, within InternetFlowCapWindow.
	time.Sleep(time.Duration(burst/rate)*time.Second + 500*time.Millisecond)
	if r := s.tcpDial(t, flood, facet, "tcp.example.com", "5432", "tailnet"); r["ok"] != true {
		t.Fatalf("the first socket after the flood: %v", r)
	}
	capRecords := func() []string {
		var out []string
		for _, rec := range e.Audit("").Items {
			if rec.Kind == "deny" && rec.Code == netd.CodeInternetFlowLimit {
				out = append(out, rec.Dst+" "+string(rec.Detail))
			}
		}
		return out
	}
	deadline := time.Now().Add(netd.InternetFlowCapWindow)
	for len(capRecords()) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no deny record with %s after the episode ended", netd.CodeInternetFlowLimit)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Records reach mgmt in order, so a record per refusal would be here
	// by now, ahead of the episode's.
	recs := capRecords()
	if len(recs) != 1 {
		t.Fatalf("want one deny record for the refused flood, got %d: %v", len(recs), recs)
	}
	for _, want := range []string{"tcp.example.com:5432 ", "internet flow cap: " + strconv.Itoa(refused) + " new internet flows refused", "cap 1/s, bursts of 5"} {
		if !strings.Contains(recs[0], want) {
			t.Fatalf("the episode's record %s: want %q", recs[0], want)
		}
	}
}

// TestNodeTCPEgress (issue #914): a Node app's CONNECT tunnel through its
// egress proxy is its HTTP(S) on ports 80 and 443 (Node's fetch() and
// http(s) tunnel every request, even http://) and a raw socket on any
// other port, which to an internet destination needs tailnet.egress.tcp.
func TestNodeTCPEgress(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("short")
	}
	if _, err := os.Stat(hostdtest.NodeDeps()); err != nil {
		t.Skip("node tier deps not installed (make test-node)")
	}
	s := startTCPInternetSuite(t, 0)
	e := s.e
	// deploy runs the nodeprobe fixture as workload with egress added to
	// its tailnet ("" = none).
	deploy := func(workload, egress string) hostd.ObjectStatus {
		t.Helper()
		files, err := hostdtest.BuildNode(hostdtest.Fixture("nodeprobe"), nil)
		if err != nil {
			t.Fatal(err)
		}
		cfg := strings.Replace(string(files["tailworks.jsonc"]), `"name": "nodeprobe"`, `"name": "`+workload+`"`, 1)
		if egress != "" {
			cfg = strings.Replace(cfg, `"tailnet": { "tags": ["tag:tw-wl-nodeprobe"] }`, `"tailnet": { "tags": ["tag:tw-wl-nodeprobe"], "egress": {`+egress+`} }`, 1)
			if !strings.Contains(cfg, egress) {
				t.Fatalf("the fixture's tailnet key changed; update the test:\n%s", cfg)
			}
		}
		files["tailworks.jsonc"] = []byte(cfg)
		wl := e.WaitActive(workload, e.DeployFiles(files, workload), 60*time.Second)
		s.waitPeer(wl.IP)
		return wl
	}
	// tunnel has the app open a CONNECT tunnel to host:port through its
	// egress proxy and returns the proxy's status and tw-error.
	tunnel := func(wl hostd.ObjectStatus, hostport string) (float64, string) {
		t.Helper()
		code, r := s.getJSON("http://" + wl.IP + "/egress?" + url.Values{"mode": {"connect"}, "url": {"http://" + hostport + "/"}}.Encode())
		if code != 200 {
			t.Fatalf("CONNECT %s: %d %v", hostport, code, r)
		}
		st, _ := r["status"].(float64)
		te, _ := r["twError"].(string)
		return st, te
	}
	wl := deploy("nodeprobe-tcp-off", "")
	if st, te := tunnel(wl, "tcp.example.com:5432"); st != 403 || te != netd.CodeTCPEgressUnavailable {
		t.Fatalf("a socket to an internet destination without tailnet.egress.tcp: %v %q, want 403 %s", st, te, netd.CodeTCPEgressUnavailable)
	}
	if st, te := tunnel(wl, "tcp.example.com:443"); st != 200 {
		t.Fatalf("port 443 is the app's HTTPS (tailnet.egress.internet's default): %v %q, want 200", st, te)
	}
	wl = deploy("nodeprobe-tcp-on", `"tcp": ["tcp.example.com:5432"]`)
	if st, te := tunnel(wl, "tcp.example.com:5432"); st != 200 {
		t.Fatalf("a socket the workload's tailnet.egress.tcp lists: %v %q, want 200", st, te)
	}
}
