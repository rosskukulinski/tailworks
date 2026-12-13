package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rosskukulinski/tailworks/netd/publicip"
)

// TCPEgress is tailworks.jsonc tailnet.egress.tcp (ADR-052 amendment of
// 2026-12-13, issue #914): whether raw TCP sockets from the workload
// (stock connect(), node:net, ctx.tailnet.connect(), a Node app's CONNECT
// to a port that isn't HTTP's) may reach the internet. fetch() is not
// affected (tailnet.egress.internet), and neither are sockets to tailnet
// peers.
//
//	absent, false, []   refused (tcp_egress_unavailable)
//	true                any internet destination tailnet.egress.internet allows
//	[...]               only these (host, "*.suffix", IP, CIDR, each with an
//	                    optional :port), and tailnet.egress.internet must
//	                    allow them too
//
// The SSRF guard and the port policy apply in every case: a tcp entry
// doesn't open port 25 (that stays tailnet.egress.internet's entry). A
// bundle that sets the key needs hosts with the tcp-egress feature
// (internal/features): an older hostd ignores it and allows every socket.
type TCPEgress struct {
	// Set is false when the key is absent.
	Set bool
	// All is true for `true`; Hosts is the list form (non-nil, maybe
	// empty). With Set and neither, the value was false.
	All   bool
	Hosts []string
}

// UnmarshalJSON accepts true, false, null (absent) or an array of
// host[:port] entries.
func (e *TCPEgress) UnmarshalJSON(b []byte) error {
	set, all, hosts, err := parseEgressSetting("tailnet.egress.tcp", b)
	if err != nil {
		return err
	}
	*e = TCPEgress{Set: set, All: all, Hosts: hosts}
	return nil
}

// On reports whether raw TCP sockets to the internet are allowed at all.
func (e TCPEgress) On() bool {
	return e.Set && (e.All || len(e.Hosts) > 0)
}

// Allow is the sockets' own allowlist: nil for `true` (wherever
// tailnet.egress.internet allows), else the list.
func (e TCPEgress) Allow() []string {
	if !e.Set || e.All {
		return nil
	}
	return e.Hosts
}

// parseEgressSetting parses the value of an egress key that takes true,
// false, null (absent) or a list of host[:port] entries (the shape
// tailnet.egress.internet and tailnet.egress.tcp share). key names the
// setting in errors.
func parseEgressSetting(key string, b []byte) (set, all bool, hosts []string, err error) {
	b = bytes.TrimSpace(b)
	switch string(b) {
	case "null":
		return false, false, nil, nil
	case "true":
		return true, true, nil, nil
	case "false":
		return true, false, nil, nil
	}
	if err := json.Unmarshal(b, &hosts); err != nil {
		return false, false, nil, errors.New(key + ": want true, false or a list of hosts")
	}
	if hosts == nil {
		hosts = []string{}
	}
	for _, h := range hosts {
		if strings.Contains(h, "%") {
			return false, false, nil, fmt.Errorf("%s: %q: an IPv6 address may not carry a zone (%%)", key, h)
		}
		if !publicip.EntryPortOK(h) {
			return false, false, nil, fmt.Errorf("%s: %q: a host may be followed by \":<port>\" (1-65535), as in \"smtp.example.com:25\"", key, h)
		}
	}
	return true, false, hosts, nil
}
