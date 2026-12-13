package netd_test

// Property tests for the public (Funnel) ingress's header handling (#951;
// security/audit-2026-12/fuzzing.md row 21; THREAT-MODEL.md B8). Random
// header sets go through the real path: the public listener, servePublic,
// UnixUpstream (the httputil.ReverseProxy hostd gets its requests from)
// and a recording HTTP server on a unix socket that stands in for hostd's
// ingress handler. The oracles compare what that server receives with
// what the ingress decided:
//
//  1. Hop-by-hop headers (Connection, Keep-Alive, Proxy-Authenticate,
//     Proxy-Authorization, TE, Trailer, Transfer-Encoding, Upgrade, and
//     every header a Connection token names) never reach the upstream on
//     the plain path; on an upgrade only "Connection: Upgrade" and the
//     Upgrade header do. "TE: trailers" is the one exception, which
//     httputil.ReverseProxy forwards on purpose (Go issue 21096).
//  2. The upgrade decision is consistent. A request netd admits as plain
//     never reaches the upstream as an upgrade (so the Upgrade route list
//     and UpgradeLifetime cannot be bypassed), and a request netd treats
//     as an upgrade is refused upgrade_not_allowed off an Upgrade route
//     and never forwarded. Where isUpgrade and RFC 7230 token semantics
//     (what the proxy and the upstream apply) disagree, the gap is logged
//     and fails under TW_FUZZ_STRICT=1 (gap "upgrade-decision", FZ-14, #1032).
//  3. Identity headers arrive with the values the ingress set, never the
//     client's: CF-Connecting-IP and X-Forwarded-For (the FunnelConn
//     source), X-Forwarded-Proto: https, x-tw-object (DeliverTo) and the
//     x-tw-cf blob (a requester, never a caller). Every other header
//     isIdentityHeader strips is absent, in any spelling, duplicated or
//     not, on the WebSocket path too, and the client's values appear in no
//     trailer either. Known gap (strict): a Connection token naming one of
//     netd's own stamped headers makes the proxy delete it
//     (gap "connection-token-deletes-stamped", FZ-13, #1031).
//
// The generator is seeded (TW_PROP_SEED overrides) and bounded, so the
// test stays well under 5 s under -race. The regression table runs first;
// it holds the inputs behind each known gap, so the gaps stay visible in
// every run until they are fixed.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/publicspec"
	"github.com/rosskukulinski/tailworks/netd"
)

// propDeliverTo is newPubEnv's default DeliverTo, stamped as x-tw-object.
const propDeliverTo = "wl-entry"

// propStamped are the headers the ingress sets itself (public.go CONTRACT
// step 3 and 4), by canonical name, with the value the oracle expects
// (nil: checked separately).
func propStamped(ip string) map[string][]string {
	return map[string][]string{
		"Cf-Connecting-Ip":  {ip},
		"X-Forwarded-For":   {ip},
		"X-Forwarded-Proto": {"https"},
		"X-Tw-Cf":           nil,
		"X-Tw-Object":       {propDeliverTo},
	}
}

// propHopByHop are the hop-by-hop headers of RFC 2616 §13.5.1 as
// httputil.ReverseProxy lists them, by canonical name.
var propHopByHop = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Proxy-Connection":    true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

// propSeen is one request as the upstream (hostd's side of the unix
// socket) received it.
type propSeen struct {
	header   http.Header
	trailer  http.Header
	upgraded bool // Connection carried the Upgrade token and Upgrade was set
}

// propUpstream records requests by path and completes an upgrade with a
// 101 that echoes the requested protocol, then one line through the
// tunnel.
type propUpstream struct {
	mu   sync.Mutex
	seen map[string]*propSeen
}

func (u *propUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body) // trailers are parsed at EOF
	s := &propSeen{header: r.Header.Clone(), trailer: r.Trailer.Clone(),
		upgraded: hasToken(r.Header["Connection"], "upgrade") && r.Header.Get("Upgrade") != ""}
	u.mu.Lock()
	u.seen[r.URL.Path] = s
	u.mu.Unlock()
	if !s.upgraded {
		w.Header().Set("x-upstream", "1")
		io.WriteString(w, "ok")
		return
	}
	c, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer c.Close()
	fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: %s\r\nConnection: Upgrade\r\n\r\ntunnel\n", r.Header.Get("Upgrade"))
	brw.Flush()
}

func (u *propUpstream) get(path string) *propSeen {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seen[path]
}

// hasToken is RFC 7230 token-list membership as net/http and
// httputil.ReverseProxy apply it: ASCII whitespace and ASCII case only.
func hasToken(values []string, token string) bool {
	for _, v := range values {
		for t := range strings.SplitSeq(v, ",") {
			if asciiEqualFold(textproto.TrimString(t), token) {
				return true
			}
		}
	}
	return false
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// connNamed is the set of canonical header names the client's Connection
// header names, as httputil.ReverseProxy.removeHopByHopHeaders deletes
// them.
func connNamed(values []string) map[string]bool {
	m := map[string]bool{}
	for _, v := range values {
		for t := range strings.SplitSeq(v, ",") {
			if t = textproto.TrimString(t); t != "" {
				m[textproto.CanonicalMIMEHeaderKey(t)] = true
			}
		}
	}
	return m
}

// propCase is one generated request.
type propCase struct {
	name    string
	route   string // "plain" (no upgrades) or "ws" (upgrades allowed)
	path    string
	method  string
	lines   []string // header lines without CRLF, as sent
	body    string
	chunked bool
	trailer []string // trailer lines after the last chunk (chunked only)
	custom  string   // a plain client header that must pass through, or ""
	marker  string   // appears in every client-chosen identity value
	src     netip.AddrPort
}

func (c *propCase) raw() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nHost: x\r\n", c.method, c.path)
	for _, l := range c.lines {
		b.WriteString(l + "\r\n")
	}
	switch {
	case c.chunked:
		b.WriteString("Transfer-Encoding: chunked\r\n\r\n")
		if c.body != "" {
			fmt.Fprintf(&b, "%x\r\n%s\r\n", len(c.body), c.body)
		}
		b.WriteString("0\r\n")
		for _, l := range c.trailer {
			b.WriteString(l + "\r\n")
		}
		b.WriteString("\r\n")
	case c.body != "":
		fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(c.body), c.body)
	default:
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

// propGaps counts the known gaps seen in a run (strict mode fails on
// them) and the observations that are not findings.
type propGaps struct {
	mu     sync.Mutex
	strict bool
	n      map[string]int
	first  map[string]string
	infos  map[string]int
}

func (g *propGaps) note(t *testing.T, kind, detail string) {
	g.mu.Lock()
	g.n[kind]++
	if _, ok := g.first[kind]; !ok {
		g.first[kind] = detail
	}
	g.mu.Unlock()
	if g.strict {
		t.Errorf("known gap %s: %s", kind, detail)
	}
}

func (g *propGaps) info(kind string) {
	g.mu.Lock()
	g.infos[kind]++
	g.mu.Unlock()
}

func sortedKeys(m map[string]int) []string {
	return slices.Sorted(func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	})
}

func (g *propGaps) report(t *testing.T) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, k := range sortedKeys(g.n) {
		t.Logf("known gap %s: %d case(s), e.g. %s (TW_FUZZ_STRICT=1 fails on it)", k, g.n[k], g.first[k])
	}
	for _, k := range sortedKeys(g.infos) {
		t.Logf("observed %s: %d case(s)", k, g.infos[k])
	}
}

// propIdentityNames are client headers isIdentityHeader strips, plus the
// ones the ingress stamps, in their usual spelling.
var propIdentityNames = []string{
	"x-tw-cf", "x-tw-object", "x-tw-caller", "x-tw-as", "tw-class",
	"CF-Connecting-IP", "cf-ipcountry", "cf-ray",
	"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "Forwarded",
	"X-Real-IP", "True-Client-IP", "x-poi-token",
	"Tailscale-User-Login", "Tailscale-Ingress-Src", "Tailscale-Node-Caps",
	"Tailnet-Assertion", "Proxy-Authorization",
}

var propConnTokens = []string{
	"close", "keep-alive", "upgrade", "Upgrade", "UPGRADE", "te",
	"x-tw-cf", "X-Tw-Object", "cf-connecting-ip", "x-forwarded-for", "X-Forwarded-Proto",
	"\xc2\xa0upgrade", // U+00A0: strings.TrimSpace trims it, RFC 7230 OWS does not
	"",
}

var propUpgradeValues = []string{"websocket", "WebSocket", "h2c", "websocket, h2c", "tw-proto/1", ""}

var propSrcs = []netip.Addr{
	netip.MustParseAddr("203.0.113.7"),
	netip.MustParseAddr("198.51.100.23"),
	netip.MustParseAddr("192.0.2.9"),
	netip.MustParseAddr("2001:db8::1"),
}

// spell respells a header name: the server canonicalizes any casing, and
// the '_' spelling is what a CGI-style backend folds a name to (FZ-07).
func spell(r *rand.Rand, name string) string {
	switch r.IntN(6) {
	case 0:
		return strings.ToLower(name)
	case 1:
		return strings.ToUpper(name)
	case 2:
		return textproto.CanonicalMIMEHeaderKey(name)
	case 3:
		return strings.ReplaceAll(name, "-", "_")
	case 4:
		b := []byte(name)
		for i, c := range b {
			if r.IntN(2) == 0 {
				b[i] = byte(strings.ToUpper(string(c))[0])
			} else {
				b[i] = byte(strings.ToLower(string(c))[0])
			}
		}
		return string(b)
	}
	return name
}

// ows is optional whitespace around a token, with the odd obs-text byte.
func ows(r *rand.Rand) string {
	switch r.IntN(10) {
	case 0, 1, 2:
		return " "
	case 3:
		return "\t"
	case 4:
		return "  "
	case 5:
		return "\xc2\xa0"
	}
	return ""
}

func identityValue(r *rand.Rand, marker string) string {
	switch r.IntN(4) {
	case 0:
		return marker
	case 1:
		return marker + ", 5.6.7.8"
	case 2:
		return `{"tailscale":{"caller":{"nodeId":"` + marker + `","tags":["tag:admin"]}},"objectId":"` + marker + `"}`
	}
	return "198.51.100.1 " + marker
}

func (c *propCase) addIdentity(r *rand.Rand) {
	name := propIdentityNames[r.IntN(len(propIdentityNames))]
	c.lines = append(c.lines, spell(r, name)+":"+ows(r)+identityValue(r, c.marker))
	if r.IntN(3) == 0 { // a duplicate in another spelling
		c.lines = append(c.lines, spell(r, name)+": "+c.marker+"-dup")
	}
}

func (c *propCase) addConnection(r *rand.Rand) {
	k := 1 + r.IntN(3)
	toks := make([]string, k)
	for i := range toks {
		toks[i] = ows(r) + propConnTokens[r.IntN(len(propConnTokens))] + ows(r)
	}
	if k > 1 && r.IntN(4) == 0 { // two Connection lines
		c.lines = append(c.lines, spell(r, "Connection")+": "+toks[0], spell(r, "Connection")+": "+strings.Join(toks[1:], ","))
		return
	}
	c.lines = append(c.lines, spell(r, "Connection")+": "+strings.Join(toks, ","))
}

func (c *propCase) addHop(r *rand.Rand) {
	hops := []string{
		"Keep-Alive: timeout=5, max=1000",
		`Proxy-Authenticate: Basic realm="x"`,
		"Proxy-Authorization: Basic " + c.marker,
		"TE: trailers",
		"te: gzip",
		"TE: trailers, deflate;q=0.5",
		"Trailer: X-Tw-Cf",
		"Trailer: x-forwarded-for, X-Tw-Object",
		"Proxy-Connection: keep-alive",
	}
	name, val, _ := strings.Cut(hops[r.IntN(len(hops))], ":")
	c.lines = append(c.lines, spell(r, name)+":"+val)
}

func (c *propCase) addUpgrade(r *rand.Rand) {
	c.lines = append(c.lines, spell(r, "Upgrade")+": "+propUpgradeValues[r.IntN(len(propUpgradeValues))])
}

// addUpgradePair is a well-formed upgrade request, as a WebSocket client
// sends it.
func (c *propCase) addUpgradePair(r *rand.Rand) {
	conn := []string{"Upgrade", "upgrade", "keep-alive, Upgrade", "Upgrade, close", "Upgrade, x-tw-cf"}[r.IntN(5)]
	c.lines = append(c.lines, spell(r, "Connection")+": "+conn, spell(r, "Upgrade")+": websocket")
}

// addCustom is a plain client header, the positive control: it reaches the
// upstream unchanged unless a Connection token names it. (The spelling is
// fixed here, as the '_' respelling is a different header once
// canonicalized.)
func (c *propCase) addCustom(r *rand.Rand) {
	c.custom = spell(r, "X-Custom-"+strconv.Itoa(r.IntN(1000)))
	c.lines = append(c.lines, c.custom+": "+c.marker)
	if r.IntN(3) == 0 { // named in Connection: the proxy must drop it
		c.lines = append(c.lines, "Connection: "+c.custom)
	}
}

func (c *propCase) addBody(r *rand.Rand) {
	if c.method == "GET" {
		return
	}
	switch r.IntN(3) {
	case 0:
		return
	case 1:
		c.body = "b=" + c.marker
	case 2:
		c.chunked, c.body = true, "b="+c.marker
		if r.IntN(2) == 0 {
			c.trailer = append(c.trailer, spell(r, propIdentityNames[r.IntN(len(propIdentityNames))])+": "+c.marker)
			if r.IntN(2) == 0 {
				c.lines = append(c.lines, "Trailer: X-Tw-Cf, x-forwarded-for")
			}
		}
	}
}

func randomCases(seed uint64, n int) []*propCase {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	cases := make([]*propCase, 0, n)
	for i := range n {
		c := &propCase{name: "rand#" + strconv.Itoa(i), marker: fmt.Sprintf("FORGED-%d-%d", seed%1000, i)}
		c.src = netip.AddrPortFrom(propSrcs[r.IntN(len(propSrcs))], uint16(1024+r.IntN(60000)))
		c.route = []string{"plain", "ws"}[r.IntN(2)]
		c.path = "/" + c.route + "/c" + strconv.Itoa(i)
		c.method = []string{"GET", "GET", "POST", "POST", "PUT"}[r.IntN(5)]
		if c.route == "ws" && r.IntN(5) < 3 {
			c.method = "GET"
			c.addUpgradePair(r)
		}
		for range 1 + r.IntN(6) {
			switch r.IntN(10) {
			case 0, 1, 2, 3:
				c.addIdentity(r)
			case 4, 5:
				c.addConnection(r)
			case 6, 7:
				c.addHop(r)
			case 8:
				c.addUpgrade(r)
			case 9:
				c.addCustom(r)
			}
		}
		c.addBody(r)
		cases = append(cases, c)
	}
	return cases
}

// regressionCases are the hand-written inputs behind each oracle and each
// known gap. "FORGED" in a line is the case's marker.
func regressionCases() []*propCase {
	var out []*propCase
	mk := func(name, route, method string, lines ...string) *propCase {
		c := &propCase{name: name, route: route, method: method, marker: "FORGED-" + name,
			path: "/" + route + "/" + name, src: netip.MustParseAddrPort("203.0.113.7:40001")}
		for _, l := range lines {
			c.lines = append(c.lines, strings.ReplaceAll(l, "FORGED", c.marker))
		}
		out = append(out, c)
		return c
	}
	// Gap connection-token-deletes-stamped (FZ-13, #1031): a Connection token naming one of
	// netd's stamped headers makes the proxy delete it (RFC 7230 §6.1).
	// X-Forwarded-* survive, as KeepForwarded copies them back.
	mk("conn-names-cf", "plain", "GET", "Connection: x-tw-cf")
	mk("conn-names-object", "plain", "GET", "Connection: close, X-Tw-Object")
	mk("conn-names-client-ip", "plain", "POST", "Connection: CF-Connecting-IP, keep-alive")
	mk("conn-names-forwarded", "plain", "GET", "Connection: X-Forwarded-For, X-Forwarded-Proto")
	mk("ws-conn-names-cf", "ws", "GET", "Connection: Upgrade, x-tw-cf", "Upgrade: websocket")
	// Gap upgrade-decision (FZ-14, #1032): isUpgrade takes either header alone, and trims
	// Unicode whitespace; the proxy and the upstream apply RFC 7230 (the
	// Connection token and the Upgrade header, ASCII whitespace).
	mk("upgrade-no-connection", "ws", "GET", "Upgrade: websocket")
	mk("upgrade-no-connection-plain", "plain", "GET", "Upgrade: websocket")
	mk("connection-upgrade-no-upgrade", "ws", "GET", "Connection: upgrade")
	mk("connection-upgrade-empty-upgrade", "ws", "GET", "Connection: Upgrade", "Upgrade:")
	mk("nbsp-upgrade", "ws", "GET", "Connection: \xc2\xa0upgrade", "Upgrade: websocket")
	// Identity in every spelling (RT3-18/H18, FZ-07), duplicated, on the
	// WebSocket path, and as hop-by-hop headers.
	mk("underscore", "plain", "GET", "X_TW_CF: FORGED", "x_forwarded_for: FORGED", "TAILSCALE_USER_LOGIN: FORGED", "CF_CONNECTING_IP: FORGED")
	mk("dup-xff", "plain", "GET", "x-forwarded-for: FORGED", "X-Forwarded-For: FORGED, 5.6.7.8", "X-FORWARDED-FOR: FORGED")
	mk("ws-identity", "ws", "GET", "Connection: Upgrade", "Upgrade: websocket", "x-tw-cf: FORGED", "x-tw-object: FORGED", "CF-Connecting-IP: FORGED", "Tailscale-User-Login: FORGED", "X-Forwarded-Proto: http")
	mk("hop-and-proxy-auth", "plain", "GET", "Proxy-Authorization: Basic FORGED", "Proxy-Authenticate: Basic", "Keep-Alive: timeout=5", "TE: trailers, gzip", "Trailer: X-Tw-Cf", "Proxy-Connection: keep-alive")
	mk("ws-plain-is-plain", "ws", "GET", "Connection: keep-alive", "Upgrade:")
	// Trailers: a client-chosen identity value in a chunked trailer.
	c := mk("trailer-identity", "plain", "POST", "Trailer: X-Tw-Cf, x-forwarded-for")
	c.chunked, c.body = true, "b=1"
	c.trailer = []string{"X-Tw-Cf: " + c.marker, "x-forwarded-for: " + c.marker, "Tailscale-User-Login: " + c.marker}
	c = mk("trailer-identity-unannounced", "plain", "POST")
	c.chunked, c.body = true, "b=1"
	c.trailer = []string{"X-Tw-Cf: " + c.marker, "cf-connecting-ip: " + c.marker}
	return out
}

// dialRaw opens a connection to the public listener that netd sees as
// coming from src (e.dialAs without the per-conn Cleanup).
func dialRaw(e *pubEnv, src netip.AddrPort) (net.Conn, error) {
	e.mapped.Store(true)
	e.mu.Lock()
	addr := e.addr
	e.mu.Unlock()
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	e.srcs.Store(c.LocalAddr().String(), src)
	return c, nil
}

func (c *propCase) run(t *testing.T, e *pubEnv, up *propUpstream, gaps *propGaps) {
	raw := c.raw()
	fail := func(format string, args ...any) {
		t.Errorf("%s: %s\nrequest:\n%q", c.name, fmt.Sprintf(format, args...), raw)
	}
	parsed, perr := http.ReadRequest(bufio.NewReader(bytes.NewReader(raw)))
	conn, err := dialRaw(e, c.src)
	if err != nil {
		fail("dial: %v", err)
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := conn.Write(raw); err != nil {
		fail("write: %v", err)
		return
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		fail("read response: %v", err)
		return
	}
	var body string
	if resp.StatusCode == http.StatusSwitchingProtocols {
		body, _ = br.ReadString('\n')
	} else {
		b, _ := io.ReadAll(resp.Body)
		body = string(b)
	}
	resp.Body.Close()
	seen := up.get(c.path)
	code := resp.Header.Get(netd.HeaderError)

	if perr != nil {
		// net/http refuses the request before servePublic runs.
		if resp.StatusCode != http.StatusBadRequest || seen != nil {
			fail("malformed request (%v): %d %s, upstream saw it: %v", perr, resp.StatusCode, code, seen != nil)
		}
		return
	}
	netdUp := netd.IsUpgrade(parsed)
	rfcUp := hasToken(parsed.Header["Connection"], "upgrade") && parsed.Header.Get("Upgrade") != ""
	named := connNamed(parsed.Header["Connection"])
	ip := c.src.Addr().Unmap().String()

	// Oracle 2a: off an Upgrade route, what netd calls an upgrade is
	// refused and never forwarded.
	if c.route == "plain" && netdUp {
		if resp.StatusCode != http.StatusForbidden || code != "upgrade_not_allowed" {
			fail("upgrade off an Upgrade route: %d %s, want 403 upgrade_not_allowed", resp.StatusCode, code)
		}
		if seen != nil {
			fail("a refused upgrade reached the upstream")
		}
		if !rfcUp {
			gaps.note(t, "upgrade-decision", c.name+": refused upgrade_not_allowed, but by RFC 7230 the request is not an upgrade (the proxy would have forwarded it as plain)")
		}
		return
	}
	if seen == nil {
		fail("%d %s %q: nothing reached the upstream", resp.StatusCode, code, body)
		return
	}
	// Oracle 2b: the upstream sees an upgrade exactly when RFC 7230 token
	// semantics say so, and never when netd admitted the request as plain.
	if seen.upgraded != rfcUp {
		fail("upstream saw upgrade=%v, RFC 7230 semantics say %v", seen.upgraded, rfcUp)
	}
	if seen.upgraded && !netdUp {
		fail("the proxy upgraded a request netd admitted as plain (Upgrade route policy and UpgradeLifetime bypassed)")
	}
	if netdUp && !seen.upgraded {
		gaps.note(t, "upgrade-decision", c.name+": netd treated the request as an upgrade (no request timeout, UpgradeLifetime bound) but the upstream saw a plain request")
	}
	if seen.upgraded {
		if resp.StatusCode != http.StatusSwitchingProtocols || body != "tunnel\n" {
			fail("upgrade: %d %q, want 101 and the tunnelled line", resp.StatusCode, body)
		}
	} else if resp.StatusCode != http.StatusOK || body != "ok" || resp.Header.Get("x-upstream") != "1" {
		fail("plain: %d %s %q, want the upstream's 200 ok", resp.StatusCode, code, body)
	}

	// Oracle 1: hop-by-hop headers, and headers a Connection token names,
	// never reach the upstream; an upgrade carries exactly its two.
	stamped := propStamped(ip)
	for k, vs := range seen.header {
		ck := textproto.CanonicalMIMEHeaderKey(k)
		switch {
		case ck == "Te" && len(vs) == 1 && vs[0] == "trailers":
			// The documented ReverseProxy exception (Go issue 21096).
		case seen.upgraded && ck == "Connection" && len(vs) == 1 && asciiEqualFold(vs[0], "Upgrade"):
		case seen.upgraded && ck == "Upgrade" && len(vs) == 1 && asciiEqualFold(vs[0], parsed.Header.Get("Upgrade")):
		case propHopByHop[ck]:
			fail("hop-by-hop header %s: %q reached the upstream", k, vs)
		case named[ck]:
			if _, isStamped := stamped[ck]; !isStamped {
				fail("header %s: %q named in the client's Connection header reached the upstream", k, vs)
			}
		}
	}
	if c.custom != "" {
		ck := textproto.CanonicalMIMEHeaderKey(c.custom)
		got := seen.header.Values(ck)
		if named[ck] && len(got) != 0 {
			fail("client header %s named in Connection reached the upstream: %q", ck, got)
		}
		if !named[ck] && !slices.Equal(got, []string{c.marker}) {
			fail("client header %s did not pass through unchanged: %q", ck, got)
		}
	}

	// Oracle 3: identity headers carry the ingress's values and nothing of
	// the client's, in headers and trailers.
	for ck, want := range stamped {
		got := seen.header.Values(ck)
		if len(got) == 0 {
			if named[ck] {
				gaps.note(t, "connection-token-deletes-stamped", c.name+": the client's Connection header named "+ck+" and the proxy deleted netd's value before the upstream")
			} else {
				fail("the ingress's %s is missing at the upstream", ck)
			}
			continue
		}
		if want != nil && !slices.Equal(got, want) {
			fail("%s at the upstream is %q, the ingress set %q", ck, got, want)
		}
	}
	if cf := seen.header.Values("X-Tw-Cf"); len(cf) == 1 {
		var blob struct {
			Tailscale struct {
				Caller    json.RawMessage `json:"caller"`
				Requester netd.PublicRequester
			} `json:"tailscale"`
			ObjectID string `json:"objectId"`
		}
		if err := json.Unmarshal([]byte(cf[0]), &blob); err != nil {
			fail("cf blob %q: %v", cf[0], err)
		} else if blob.Tailscale.Caller != nil || blob.Tailscale.Requester.Kind != "public" || blob.Tailscale.Requester.IP != ip ||
			blob.Tailscale.Requester.Proto != "https" || blob.ObjectID != propDeliverTo || strings.Contains(cf[0], c.marker) {
			fail("cf blob %q: want requester %s, no caller, objectId %s", cf[0], ip, propDeliverTo)
		}
	} else if len(cf) > 1 {
		fail("%d cf blobs at the upstream: %q", len(cf), cf)
	}
	for k, vs := range seen.header {
		if _, isStamped := stamped[textproto.CanonicalMIMEHeaderKey(k)]; isStamped {
			continue
		}
		if netd.IsIdentityHeader(k) {
			fail("client identity header %s: %q reached the upstream", k, vs)
		}
	}
	for k, vs := range seen.header {
		for _, v := range vs {
			if netd.IsIdentityHeader(k) && strings.Contains(v, c.marker) {
				fail("a client value reached the upstream in identity header %s: %q", k, v)
			}
		}
	}
	for k, vs := range seen.trailer {
		if !netd.IsIdentityHeader(k) {
			continue
		}
		for _, v := range vs {
			if strings.Contains(v, c.marker) {
				fail("a client value reached the upstream in identity trailer %s: %q", k, v)
			}
		}
		// The announced name arrives (the proxy clones req.Trailer before
		// the body is read), the client's value never does.
		g := "trailer-name-without-value"
		if len(vs) > 0 {
			g = "trailer-name-with-a-value"
		}
		gaps.info(g)
	}
}

func propLimits() publicspec.Limits {
	l := publicspec.Defaults
	l.RPS, l.Burst, l.IPRPS, l.IPBurst = 1e6, 1e6, 1e6, 1e6
	l.MaxConns, l.MaxConnsPerIP = 4096, 4096
	return l
}

func TestPublicIngressProps(t *testing.T) {
	seed, n := uint64(951), 400
	if s := os.Getenv("TW_PROP_SEED"); s != "" {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("TW_PROP_SEED: %v", err)
		}
		seed = v
	}
	gaps := &propGaps{strict: os.Getenv("TW_FUZZ_STRICT") != "", n: map[string]int{}, first: map[string]string{}, infos: map[string]int{}}
	t.Logf("seed %d, %d random cases after %d regression cases (TW_PROP_SEED overrides the seed)", seed, n, len(regressionCases()))

	// The upstream: UnixUpstream's reverse proxy to a recorder on a unix
	// socket, where hostd's ingress handler sits in production.
	up := &propUpstream{seen: map[string]*propSeen{}}
	sock := filepath.Join(newRundir(t), "up.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: up}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	e := newPubEnv(t, netd.PublicOptions{Routes: []string{"/plain/*", "/ws/*"}, Upgrade: []string{"/ws/*"}, Limits: propLimits(), Enabled: true},
		func(e *pubEnv) { e.up = netd.UnixUpstream(sock) })
	// OnPublicRequest blocks once e.recs is full; this test does not read it.
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-e.recs:
			case <-e.rejs:
			case <-done:
				return
			}
		}
	}()

	cases := append(regressionCases(), randomCases(seed, n)...)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, c := range cases {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			c.run(t, e, up, gaps)
		}()
	}
	wg.Wait()
	gaps.report(t)
}
