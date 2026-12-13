package mgmtd

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"golang.org/x/net/dns/dnsmessage"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tailcfg/nodecap"
	"tailscale.com/types/views"
)

// TestDNSAnswers (#878): the A and AAAA records of a response, through a
// CNAME, and nothing from an empty (NXDOMAIN) answer.
func TestDNSAnswers(t *testing.T) {
	t.Parallel()
	name := dnsmessage.MustNewName("chat-bot.t.ts.net.")
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{Response: true, ID: 7})
	b.StartQuestions()
	b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET})
	b.StartAnswers()
	hdr := func(typ dnsmessage.Type) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name, Type: typ, Class: dnsmessage.ClassINET, TTL: 60}
	}
	b.CNAMEResource(hdr(dnsmessage.TypeCNAME), dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName("bot.t.ts.net.")})
	b.AResource(hdr(dnsmessage.TypeA), dnsmessage.AResource{A: [4]byte{100, 111, 0, 2}})
	b.AAAAResource(hdr(dnsmessage.TypeAAAA), dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("fd7a:115c:a1e0::2").As16()})
	msg, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	as, err := dnsAnswers(msg)
	if err != nil || fmt.Sprint(as) != "[100.111.0.2 fd7a:115c:a1e0::2]" {
		t.Fatalf("answers: %v %v", as, err)
	}

	b = dnsmessage.NewBuilder(nil, dnsmessage.Header{Response: true, RCode: dnsmessage.RCodeNameError})
	b.StartQuestions()
	b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET})
	msg, _ = b.Finish()
	if as, err := dnsAnswers(msg); err != nil || len(as) != 0 {
		t.Fatalf("nxdomain: %v %v", as, err)
	}
	if _, err := dnsAnswers([]byte("not a dns message")); err == nil {
		t.Fatal("garbage parsed")
	}
}

// TestSelfPrefixes (#878): mgmt's own node is its addresses, its
// AllowedIPs and the VIPs of the Services it hosts (service-host), what
// its netstack delivers to mgmt's own listeners.
func TestSelfPrefixes(t *testing.T) {
	t.Parallel()
	allowed := views.SliceOf([]netip.Prefix{netip.MustParsePrefix("100.111.0.1/32"), netip.MustParsePrefix("fd7a:115c:a1e0::1/128")})
	st := &ipnstate.Status{
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.111.0.1"), netip.MustParseAddr("fd7a:115c:a1e0::1")},
		Self: &ipnstate.PeerStatus{
			AllowedIPs: &allowed,
			CapMap: tailcfg.NodeCapMap{
				nodecap.ServiceHost: []tailcfg.RawMessage{`{"svc:tw-mgmt":["100.111.0.50","fd7a:115c:a1e0::50"]}`},
			},
		},
	}
	got := selfPrefixes(st)
	for _, want := range []string{"100.111.0.1/32", "fd7a:115c:a1e0::1/128", "100.111.0.50/32", "fd7a:115c:a1e0::50/128"} {
		if !slices.Contains(got, netip.MustParsePrefix(want)) {
			t.Errorf("selfPrefixes lacks %s: %v", want, got)
		}
	}
	st.Self.CapMap = tailcfg.NodeCapMap{nodecap.ServiceHost: []tailcfg.RawMessage{`not json`}}
	if got := selfPrefixes(st); len(got) != 4 {
		t.Errorf("a malformed service-host value: %v", got)
	}
	if got := selfPrefixes(&ipnstate.Status{}); len(got) != 0 {
		t.Errorf("no node: %v", got)
	}
}

// TestWebhookTailnetHooks (#878): mgmt's webhook hooks on a hermetic
// tailnet. The node's resolver answers a peer's MagicDNS name and nothing
// for a name it doesn't know; the node's own addresses include the VIP of
// a Service control says it hosts; the tailnet-only dial reaches a peer,
// which sees mgmt's node as the caller, but never the host's network: a
// listener on 127.0.0.1 (which tsnet.Server.Dial would reach, as it would
// a 100.x address that is no peer) is not reached, and neither is a
// tailnet address no peer has.
func TestWebhookTailnetHooks(t *testing.T) {
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	mg, err := nettest.NewNode(ctx, ctl.URL, nettest.DummyKey, "ttest-mgmt", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mg.Close() })
	peer, err := nettest.NewNode(ctx, ctl.URL, nettest.DummyKey, "ttest-echo", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	if err := peer.ServeEcho(); err != nil {
		t.Fatal(err)
	}
	if err := mg.WaitPeers(ctx, peer.IP4); err != nil {
		t.Fatal(err)
	}
	var c mgmt.Config
	if err := setWebhookTailnet(&c, mg.Server, nettest.MagicDNSDomain); err != nil {
		t.Fatal(err)
	}
	// Names under the node's MagicDNS suffix are tailnet names to mgmt's
	// dialer (a Headscale base_domain is no *.ts.net).
	if c.TailnetDNSSuffix != nettest.MagicDNSDomain {
		t.Errorf("TailnetDNSSuffix = %q, want the node's MagicDNS suffix %q", c.TailnetDNSSuffix, nettest.MagicDNSDomain)
	}
	peerIP := netip.MustParseAddr(peer.IP4)

	// The node's resolver (MagicDNS).
	for _, name := range []string{"ttest-echo", "ttest-echo." + nettest.MagicDNSDomain, "TTEST-ECHO." + nettest.MagicDNSDomain + "."} {
		as, err := c.TailnetResolve(ctx, name)
		if err != nil || !slices.Contains(as, peerIP) {
			t.Errorf("resolve %s: %v %v, want %s", name, as, err, peerIP)
		}
	}
	if as, err := c.TailnetResolve(ctx, "ttest-nx"); err == nil {
		t.Errorf("resolve ttest-nx: %v, want an error", as)
	}

	// mgmt's own node, and a Service VIP once control says it hosts one.
	own, err := c.TailnetSelf(ctx)
	if err != nil || !slices.Contains(own, netip.MustParsePrefix(mg.IP4+"/32")) {
		t.Fatalf("own: %v %v, want %s", own, err, mg.IP4)
	}
	st, err := mg.LC.StatusWithoutPeers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	vip := netip.MustParsePrefix("100.120.0.77/32")
	ctl.Server.SetNodeCapMap(st.Self.PublicKey, tailcfg.NodeCapMap{
		nodecap.ServiceHost: []tailcfg.RawMessage{`{"svc:tw-mgmt":["100.120.0.77"]}`},
	})
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		own, err := c.TailnetSelf(ctx)
		if err == nil && slices.Contains(own, vip) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("own never listed the hosted Service's VIP %s: %v %v", vip, own, err)
		}
	}

	// Through the node to a peer: the peer sees mgmt's node.
	hc := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: c.TailnetOnlyDial, Proxy: nil}}
	res, err := hc.Get("http://" + peer.IP4 + "/")
	if err != nil {
		t.Fatal(err)
	}
	var rep nettest.EchoReply
	err = json.NewDecoder(res.Body).Decode(&rep)
	res.Body.Close()
	if err != nil || !slices.Contains(rep.Caller.Addrs, mg.IP4) {
		t.Fatalf("echo: %+v %v, want the caller %s", rep, err, mg.IP4)
	}

	// Never the host's network.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if conn, err := ln.Accept(); err == nil {
			conn.Close()
			accepted <- struct{}{}
		}
	}()
	for _, addr := range []string{ln.Addr().String(), "100.127.255.254:80"} {
		dctx, dcancel := context.WithTimeout(ctx, 2*time.Second)
		conn, err := c.TailnetOnlyDial(dctx, "tcp", addr)
		dcancel()
		if err == nil {
			conn.Close()
			t.Errorf("the tailnet-only dial connected to %s", addr)
		}
	}
	select {
	case <-accepted:
		t.Error("the tailnet-only dial reached the host's 127.0.0.1")
	default:
	}
	// Only checked addresses, only TCP.
	if _, err := c.TailnetOnlyDial(ctx, "tcp", "ttest-echo:80"); err == nil {
		t.Error("the tailnet-only dial took a name")
	}
	if _, err := c.TailnetOnlyDial(ctx, "udp", peer.IP4+":53"); err == nil {
		t.Error("the tailnet-only dial took udp")
	}
}
