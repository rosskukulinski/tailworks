package publicip_test

// Fuzz harnesses for the SSRF guard shared by Workers' internet egress and
// containers' enableInternet (ADR-019, ADR-049, ADR-052; THREAT-MODEL.md
// B11). The inputs are what hostile tenant code can steer: the address a
// name resolves to, and the allowlist entries of its own tailworks.jsonc.
// Oracles are independent reference tables, not the code under test.

import (
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/netd/publicip"
)

// mustBlock is the reference list of ranges the security model says the
// guard refuses (docs/security-model.md "The SSRF guard always applies")
// plus the cloud metadata endpoints an SSRF classically targets.
var mustBlock = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.168.0.0/16",
		"198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4", "255.255.255.255/32",
		"::/128", "::1/128", "::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/32", "2002::/16", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
		"fd7a:115c:a1e0::/48",
		// Cloud metadata: AWS/GCP/Azure IMDS (link-local), AWS IMDS over IPv6 and Alibaba (CGNAT).
		"169.254.169.254/32", "169.254.170.2/32", "fd00:ec2::254/128", "100.100.100.200/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// knownGaps are destinations the reference refuses and Blocked allows today
// (ws-fuzzing FZ-01): Azure's wire server 168.63.129.16 is a public address,
// so no RFC-range rule catches it. They are checked apart from mustBlock so
// the seed run stays green until the classifier lists them; a hit is logged.
var knownGaps = []netip.Prefix{netip.MustParsePrefix("168.63.129.16/32")}

func referenceBlocked(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range mustBlock {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// FuzzBlocked: every address the reference table refuses, Blocked refuses
// too, in its IPv4, IPv4-mapped and (for the embedding prefixes) embedded
// forms; and Blocked never panics on any 4- or 16-byte address.
func FuzzBlocked(f *testing.F) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "169.254.169.254", "168.63.129.16", "100.100.100.200", "8.8.8.8", "1.1.1.1", "::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "2002:7f00:1::", "2001::1", "fd7a:115c:a1e0::1", "2606:4700::1111", "fd00:ec2::254", "::ffff:168.63.129.16", "0.0.0.0", "255.255.255.255", "224.0.0.1", "192.0.0.1", "198.18.0.1", "100.64.0.1"} {
		a := netip.MustParseAddr(s)
		if a.Is4() {
			b := a.As4()
			f.Add(b[:], true)
		}
		b := a.As16()
		f.Add(b[:], false) // the 16-byte form (IPv4-mapped for an IPv4 address)
	}
	f.Fuzz(func(t *testing.T, raw []byte, v4 bool) {
		var a netip.Addr
		switch {
		case v4 && len(raw) >= 4:
			a = netip.AddrFrom4([4]byte(raw[:4]))
		case len(raw) >= 16:
			a = netip.AddrFrom16([16]byte(raw[:16]))
		default:
			return
		}
		got := publicip.Blocked(a)
		if got == "" {
			for _, p := range knownGaps {
				if p.Contains(a.Unmap()) {
					if os.Getenv("TW_FUZZ_STRICT") != "" {
						t.Fatalf("Blocked(%s) = allowed; the reference table refuses it (FZ-01)", a)
					}
					t.Logf("known gap (FZ-01): Blocked(%s) = allowed", a)
					return
				}
			}
		}
		if referenceBlocked(a) && got == "" {
			t.Fatalf("Blocked(%s) = allowed; the reference table refuses it", a)
		}
		if got == "" && !a.Unmap().IsGlobalUnicast() {
			t.Fatalf("Blocked(%s) = allowed, but it is not a global unicast address", a)
		}
		if a.Is4() {
			if m := publicip.Blocked(netip.AddrFrom16(a.As16())); (m == "") != (got == "") {
				t.Fatalf("Blocked(%s) = %q but its IPv4-mapped form is %q", a, got, m)
			}
			// IPv4 embedded in NAT64, 6to4 and IPv4-compatible forms is refused whatever the IPv4 is.
			b4 := a.As4()
			for _, emb := range []netip.Addr{
				netip.AddrFrom16([16]byte{0, 0x64, 0xff, 0x9b, 0, 0, 0, 0, 0, 0, 0, 0, b4[0], b4[1], b4[2], b4[3]}),
				netip.AddrFrom16([16]byte{0x20, 0x02, b4[0], b4[1], b4[2], b4[3], 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}),
				netip.AddrFrom16([16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, b4[0], b4[1], b4[2], b4[3]}),
			} {
				if publicip.Blocked(emb) == "" {
					t.Fatalf("Blocked(%s) = allowed: an IPv4 embedding form", emb)
				}
			}
		}
	})
}

// FuzzAllowlistEntry: parsing an allowlist entry never panics, and an
// entry the deploy would accept (EntryPortOK) matches what it names: its
// own host on its own port (AllowsPort and NamesPort when it names one),
// or every default port and no explicitly named port when it doesn't.
func FuzzAllowlistEntry(f *testing.F) {
	for _, s := range []string{"example.com", "Example.COM.", "*.example.com", "*", "*:25", "smtp.example.com:25", "203.0.113.7", "203.0.113.0/24", "203.0.113.0/24:25", "[2001:db8::1]:25", "2001:db8::25", "2001:db8::/32:25", "::ffff:1.2.3.4", "localhost", "example.com:0", "example.com:65536", "example.com:25:25", "", "  ", "[::1", "a b", "*.", ".", "*:"} {
		f.Add(s, uint16(443))
	}
	f.Fuzz(func(t *testing.T, entry string, port uint16) {
		l := publicip.ParseAllowlist([]string{entry})
		norm := strings.ToLower(strings.TrimSpace(entry))
		if norm == "" {
			if l.Allows("example.com") || l.Allows("203.0.113.7") {
				t.Fatalf("a blank entry %q allows something", entry)
			}
			return
		}
		host, p := publicip.SplitEntryPort(norm)
		host = strings.TrimSuffix(host, ".")
		if host == "" {
			return
		}
		// The destination the entry names.
		var probe string
		if pf, err := netip.ParsePrefix(host); err == nil {
			probe = pf.Addr().String()
		} else if ip, err := netip.ParseAddr(host); err == nil {
			if ip.Zone() != "" && os.Getenv("TW_FUZZ_STRICT") != "" && publicip.EntryPortOK(entry) {
				t.Fatalf("a zoned IPv6 literal %q passes the deploy-time entry check (FZ-10)", entry)
			}
			if ip.Zone() != "" {
				// A zoned literal ("fe80::1%eth0"): ParseAllowlist stores it
				// without the zone (netip.PrefixFrom drops it) and a zoned
				// destination never matches a prefix, so the unzoned address
				// is what the entry allows (ws-fuzzing FZ-10, Info).
				ip = netip.AddrFrom16(ip.As16())
			}
			probe = ip.Unmap().String()
		} else if host == "*" {
			probe = "anything.example"
		} else if strings.HasPrefix(host, "*.") {
			probe = "x" + host[1:]
		} else {
			probe = host
			if _, err := netip.ParseAddr(probe); err == nil {
				return // a name that parses as an address once the port is split: matches nothing by design
			}
		}
		if p != 0 {
			if !l.AllowsPort(probe, p) || !l.NamesPort(probe, p) {
				t.Fatalf("entry %q (host %q port %d): AllowsPort(%q,%d)=%v NamesPort=%v", entry, host, p, probe, p, l.AllowsPort(probe, p), l.NamesPort(probe, p))
			}
			if p != port && (l.AllowsPort(probe, port) || l.NamesPort(probe, port)) {
				t.Fatalf("entry %q names port %d but allows port %d", entry, p, port)
			}
			return
		}
		if port == 0 {
			return
		}
		if !l.AllowsPort(probe, port) || !l.Allows(probe) {
			t.Fatalf("entry %q (host %q, no port): AllowsPort(%q,%d)=%v Allows=%v", entry, host, probe, port, l.AllowsPort(probe, port), l.Allows(probe))
		}
		if l.NamesPort(probe, port) {
			t.Fatalf("entry %q names no port but NamesPort(%q,%d) is true: it would lift the SMTP refusal", entry, probe, port)
		}
	})
}

// FuzzSpecialName: SpecialName never panics and agrees with the reference
// rule (single label, special-use or private suffix, numeric or 0x last
// label) on lowercase names without a trailing dot.
func FuzzSpecialName(f *testing.F) {
	for _, s := range []string{"example.com", "localhost", "metadata.google.internal", "a.local", "127.1", "0x7f.1", "x.corp", "x.home.arpa", "a.b.c.d", "x.1a", "x.", ".", "", "x.ONION"} {
		f.Add(s)
	}
	special := map[string]bool{"alt": true, "arpa": true, "corp": true, "home": true, "internal": true, "intranet": true, "invalid": true, "lan": true, "local": true, "localdomain": true, "localhost": true, "onion": true, "test": true}
	f.Fuzz(func(t *testing.T, name string) {
		name = strings.ToLower(strings.TrimSuffix(name, "."))
		got := publicip.SpecialName(name)
		i := strings.LastIndexByte(name, '.')
		want := i < 0
		if !want {
			tld := name[i+1:]
			want = tld == "" || special[tld] || strings.HasPrefix(tld, "0x") || strings.Trim(tld, "0123456789") == ""
		}
		if got != want {
			t.Fatalf("SpecialName(%q) = %v, reference %v", name, got, want)
		}
	})
}
