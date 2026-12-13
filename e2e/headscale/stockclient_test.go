//go:build e2eheadscale

package headscale_test

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// stockClientPin is stock-client.txt: the one place the stock Tailscale
// client is pinned (scripts/demo-headscale.sh reads the same file).
//
//go:embed stock-client.txt
var stockClientPin string

// StockClientImages are the stock Tailscale clients (the tailscaled a user
// installs, not tsnet) that TestMixedClient and TestTwUp's stock-client
// step run against nodes built from go.mod's tailscale.com. With tsnet on
// both ends, built from the same tailscale.com, the suite can't catch a
// tailscale.com bump that breaks real clients (#738: on Headscale, a stock
// client's WireGuard handshakes to the node never complete, `tx N rx 0`).
//
// The list is stock-client.txt's non-comment lines: clients of the same
// minor as the tailscale.com in go.mod (or the stable release next to it,
// for an unstable -pre). Headscale v0.29.7 has a bug: nodes of different
// minors on it can't complete a WireGuard handshake (two stock clients,
// 1.104.7 and 1.106.4, with no tailworks involved, get 100% loss; #738,
// #746). Tailscale's own control plane doesn't have it. So the pin moves
// together with tailscale.com: a tailscale.com bump that crosses a minor
// without moving it fails here, and that is how a Headscale break across
// minors shows up. TW_HS_CLIENT_IMAGES (space separated) overrides the list.
func StockClientImages(t *testing.T) []string {
	t.Helper()
	if v := os.Getenv("TW_HS_CLIENT_IMAGES"); v != "" {
		return strings.Fields(v)
	}
	var images []string
	for _, l := range strings.Split(stockClientPin, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			images = append(images, l)
		}
	}
	if len(images) == 0 {
		t.Fatal("e2e/headscale/stock-client.txt names no stock client image")
	}
	return images
}

// stockClientTimeout bounds how long a stock client may take to get the
// workload's answer (netmap, policy, WireGuard handshake).
const stockClientTimeout = 90 * time.Second

// checkStockClient: each of StockClientImages, joined as a user (the
// caller grant from autogroup:member), calls the workload and gets the
// app's answer with itself as the verified caller. Each client is its own
// subtest, so one failing doesn't hide another's result.
func checkStockClient(t *testing.T, ctx context.Context, hs *server, magicDNS string) {
	t.Helper()
	if hs.container == "" {
		t.Log("SKIP stock-client check: external Headscale server (TW_HEADSCALE_URL)")
		return
	}
	for i, image := range StockClientImages(t) {
		_, version, _ := strings.Cut(image, ":")
		t.Run("stock-client-"+version, func(t *testing.T) {
			name := fmt.Sprintf("tw-e2e-stock%d-%s", i, strings.TrimPrefix(hs.container, "tw-e2e-hs-"))
			c := startStockClient(t, ctx, hs, image, name)
			t.Logf("versions: tailworks side tailscale.com %s; stock client %s runs tailscale %s", tailscaleModuleVersion(), image, c.version(ctx))
			b := c.get(ctx, magicDNS)
			var body struct {
				Caller struct {
					NodeID string `json:"nodeId"`
					User   *struct {
						Login string `json:"login"`
					} `json:"user"`
				} `json:"caller"`
			}
			if err := json.Unmarshal(b, &body); err != nil || body.Caller.NodeID != c.nodeID || body.Caller.User == nil {
				t.Fatalf("workload answered the stock client with %s; want the verified caller %s with its user", b, c.nodeID)
			}
			t.Logf("PASS stock client %s called the workload: caller nodeId %s user %s", image, body.Caller.NodeID, body.Caller.User.Login)
		})
	}
}

// stockClient is a stock Tailscale client in Docker, joined to the suite's
// Headscale server as an untagged user node (autogroup:member).
type stockClient struct {
	t      *testing.T
	docker string
	name   string
	image  string
	nodeID string
}

// startStockClient joins a stock client of image to hs, a server this suite
// started in Docker.
func startStockClient(t *testing.T, ctx context.Context, hs *server, image, name string) *stockClient {
	t.Helper()
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	var authKey string
	run := func(args ...string) []byte {
		t.Helper()
		out, err := exec.CommandContext(ctx, docker, args...).Output()
		if err != nil {
			msg := ""
			if ee, ok := err.(*exec.ExitError); ok {
				msg = string(ee.Stderr)
			}
			cmd := strings.Join(args, " ")
			if authKey != "" {
				cmd = strings.ReplaceAll(cmd, authKey, "<auth key>")
			}
			t.Fatalf("docker %s: %v\n%s", cmd, err, msg)
		}
		return out
	}
	// The client reaches Headscale by container name on a network of its
	// own: the server's port is published on the host's 127.0.0.1 only,
	// which a container on Linux can't reach.
	network := name + "-net"
	run("network", "create", network)
	t.Cleanup(func() { exec.Command(docker, "network", "rm", network).Run() })
	run("network", "connect", network, hs.container)
	t.Cleanup(func() { exec.Command(docker, "network", "disconnect", "-f", network, hs.container).Run() })

	var user struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(run("exec", hs.container, "headscale", "users", "create", name, "-o", "json"), &user); err != nil {
		t.Fatalf("headscale users create: %v", err)
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(run("exec", hs.container, "headscale", "preauthkeys", "create", "--user", strings.Trim(string(user.ID), `"`),
		"--ephemeral", "--expiration", "30m", "-o", "json"), &key); err != nil || key.Key == "" {
		t.Fatalf("headscale preauthkeys create: %v", err)
	}
	authKey = key.Key

	c := &stockClient{t: t, docker: docker, name: name, image: image}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command(docker, "logs", "--tail", "40", name).CombinedOutput()
			t.Logf("%s logs (tail):\n%s", name, out)
		}
		exec.Command(docker, "rm", "-f", name).Run()
	})
	run("run", "-d", "--rm", "--name", name, "--hostname", name, "--network", network,
		"--cap-add", "NET_ADMIN", "--device", "/dev/net/tun",
		"-e", "TS_AUTHKEY="+key.Key, "-e", "TS_USERSPACE=false", "-e", "TS_STATE_DIR=/tmp/ts",
		"-e", "TS_EXTRA_ARGS=--login-server=http://"+hs.container+":8080", image)

	dl := time.Now().Add(60 * time.Second)
	for {
		st, err := c.status(ctx)
		if err == nil && st.BackendState == "Running" && st.Self.ID != "" {
			c.nodeID = st.Self.ID
			break
		}
		if time.Now().After(dl) {
			t.Fatalf("stock client %s (%s) did not join Headscale in 60s: %v (state %q)", name, image, err, st.BackendState)
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("stock client %s (%s) joined as node %s", name, image, c.nodeID)
	return c
}

type stockStatus struct {
	BackendState string
	Self         struct {
		ID           string
		TailscaleIPs []string
	}
	Peer map[string]struct {
		DNSName      string
		TailscaleIPs []string
	}
}

func (c *stockClient) status(ctx context.Context) (stockStatus, error) {
	var st stockStatus
	out, err := exec.CommandContext(ctx, c.docker, "exec", c.name, "tailscale", "status", "--json").Output()
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(out, &st)
}

// version is the stock client's `tailscale version` (its first line, for
// example "1.106.4").
func (c *stockClient) version(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, c.docker, "exec", c.name, "tailscale", "version").Output()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return firstLine(strings.TrimSpace(string(out)))
}

// get fetches http://<magicDNS's IPv4>/ from the stock client and returns
// the body. It fails the test with the client's `tailscale status` line for
// the node when there is no answer within stockClientTimeout.
func (c *stockClient) get(ctx context.Context, magicDNS string) []byte {
	t := c.t
	t.Helper()
	want := strings.TrimSuffix(magicDNS, ".") + "."
	var ip, last string
	dl := time.Now().Add(stockClientTimeout)
	for time.Now().Before(dl) {
		if ip == "" {
			st, err := c.status(ctx)
			for _, p := range st.Peer {
				if strings.EqualFold(p.DNSName, want) && len(p.TailscaleIPs) > 0 {
					ip = p.TailscaleIPs[0]
				}
			}
			if ip == "" {
				last = magicDNS + " is not in the client's netmap"
				if err != nil {
					last = "tailscale status: " + err.Error()
				}
				time.Sleep(time.Second)
				continue
			}
		}
		// busybox wget, in the image: -T bounds each attempt.
		out, err := exec.CommandContext(ctx, c.docker, "exec", c.name, "wget", "-q", "-O", "-", "-T", "10", "http://"+ip+"/").CombinedOutput()
		if err == nil {
			return out
		}
		last = fmt.Sprintf("wget http://%s/: %v: %s", ip, err, strings.TrimSpace(string(out)))
		time.Sleep(time.Second)
	}
	line := "(no line for the node)"
	if ip != "" {
		out, _ := exec.Command(c.docker, "exec", c.name, "tailscale", "status").CombinedOutput()
		for _, l := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), ip+" ") {
				line = strings.TrimSpace(l)
			}
		}
	}
	t.Fatalf("a stock Tailscale client (%s) got no answer from the tailworks node %s (%s) in %v: %s\n"+
		"its `tailscale status` line for the node: %s\n"+
		"`rx 0` there means WireGuard handshakes never complete. If tailscale.com in go.mod moved to another "+
		"minor, move e2e/headscale/stock-client.txt with it (Headscale v0.29.7 breaks across minors, #738); otherwise "+
		"the tailscale.com bump breaks stock clients",
		c.image, magicDNS, ip, stockClientTimeout, last, line)
	return nil
}
