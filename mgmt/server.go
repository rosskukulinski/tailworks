package mgmt

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/tailscale/peercred"

	"github.com/rosskukulinski/tailworks/internal/procsb"
	"github.com/rosskukulinski/tailworks/internal/shutconn"
)

// Principal is the authenticated caller of an API request.
type Principal struct {
	Kind   string   // "local" (unix socket + host token), "host" (tag:tw-host), "user" (tailnet admin: autogroup:admin / github.com/rosskukulinski/tailworks/cap/admin)
	HostID string   // hosts: the registered hostID (tsnet), or Tw-Host-ID (unix)
	NodeID string   // tsnet: caller's stable node ID
	Login  string   // users: the WhoIs login (tagged admin nodes: their first tag)
	Tags   []string // tsnet: caller's tags
	// Caps are the app capabilities the caller holds toward mgmt (WhoIs
	// CapMap): github.com/rosskukulinski/tailworks/cap/admin makes a tailnet caller an admin.
	Caps []string

	// CapValues are the grants' values per capability (WhoIs CapMap);
	// MCPCap's name the MCP tools the caller may use (mcp.go).
	CapValues map[string][]json.RawMessage

	// Name is the caller's MagicDNS name (approvals.go: the approver).
	Name string
}

// Actor names the principal for audit records (deployedBy, kill by):
// the WhoIs login (or tag + node) over the tailnet, the Tw-Actor header
// on the unix socket.
func (p Principal) Actor(r *http.Request) string {
	switch p.Kind {
	case "user":
		if p.NodeID != "" && len(p.Tags) > 0 {
			return p.Login + " (" + p.NodeID + ")"
		}
		return p.Login
	case "host":
		return "host:" + p.HostID
	}
	if a := r.Header.Get("Tw-Actor"); a != "" {
		return a
	}
	return "local"
}

type principalKey struct{}

func principalOf(ctx context.Context) Principal {
	p, _ := ctx.Value(principalKey{}).(Principal)
	return p
}

// WithPrincipal attaches a principal (used by the listeners' auth wrappers).
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// HostTag is the tag hosts carry on the operator tailnet.
const HostTag = "tag:tw-host"

// MgmtTag is mgmt's own tag; the admin grant targets it.
const MgmtTag = "tag:tw-mgmt"

// AdminCap is the app capability that makes a tailnet caller a tailworks admin.
// It is granted to tag:tw-mgmt; autogroup:admin members get it from the
// base snippet, and any group, user or tag may be granted it too.
const AdminCap = "github.com/rosskukulinski/tailworks/cap/admin"

// AdminGrantSnippet is the policy grant that admits a source to mgmt's
// API (network path and the admin cap). src is "autogroup:admin" in the
// base snippet.
func AdminGrantSnippet(src string) string {
	return `{"src": ["` + src + `"], "dst": ["` + MgmtTag + `"], "ip": ["tcp:443", "tcp:80"], "app": {"` + AdminCap + `": [{}]}}`
}

// Server is the /v1 HTTP API (api/openapi.yaml; handlers in v1.go).
type Server struct {
	M *Mgmt
	// Admins, if set, are tailnet logins admitted as admins even without
	// AdminCap (an operator override; the cap is the normal path).
	Admins []string
	// Self describes mgmt's own tailnet node (GET /v1/whoami).
	Self SelfInfo
	// Listeners names what mgmt is serving on (GET /v1/status), e.g.
	// "tsnet:80", "tsnet:443", "funnel:443", "unix:/path" (local-dev).
	Listeners []string
	// Version is reported by GET /v1/status.
	Version string

	// Hosts are the Host header values TailnetHandler admits (the
	// DNS-rebinding guard, hostguard.go); nil admits any.
	Hosts *HostAllowlist

	// specValidationOff skips the request validator (validate_requests.go)
	// so the benchmarks can measure its cost and tests (direct) can reach
	// the handlers' own checks; production never sets it.
	specValidationOff bool
}

// SelfInfo is mgmt's own identity, reported to callers so `tw link` can
// learn the endpoint and tailnet.
type SelfInfo struct {
	DNSName string `json:"dnsName,omitempty"` // tw-mgmt.<tailnet>.ts.net
	Tailnet string `json:"tailnet,omitempty"` // MagicDNS suffix
	HTTPS   bool   `json:"https"`             // the API is served on :443 with the node's cert
	// Transport is how this request reached mgmt: "tsnet" (normal
	// operation) or "local-dev" (the unix socket behind --local-dev).
	Transport string `json:"transport,omitempty"`
	// NodeID is mgmt's own stable node ID (not serialised): a caller with
	// this WhoIs identity is the operator console (loopback).
	NodeID string `json:"-"`
	// IP is mgmt's tailnet IPv4.
	IP string `json:"ip,omitempty"`
}

// Loopback is <state>/mgmt/loopback.json (0600): how the tailworks CLI on the
// host machine reaches mgmt through mgmt's own tsnet node (tsnet
// Loopback: a SOCKS5 proxy on 127.0.0.1 with a per-start credential). The
// connection then arrives from mgmt's own node, which WhoIs resolves to
// the operator principal. No API runs on a unix socket in this mode.
type Loopback struct {
	Addr      string `json:"addr"`      // 127.0.0.1:port (SOCKS5 + HTTP proxy)
	ProxyCred string `json:"proxyCred"` // SOCKS5 password (user "tsnet")
	MgmtIP    string `json:"mgmtIP"`    // dial this through the proxy
	DNSName   string `json:"dnsName,omitempty"`
	HTTPS     bool   `json:"https"`
	PID       int    `json:"pid"`

	// mgmt's node as tw up checks it after the join (tw up no longer
	// joins the node itself).
	NodeID  string   `json:"nodeID,omitempty"`
	Tailnet string   `json:"tailnet,omitempty"` // MagicDNS suffix
	Tags    []string `json:"tags,omitempty"`
	Funnel  bool     `json:"funnel,omitempty"` // the node has the funnel attribute
}

// String never prints the credential.
func (Loopback) String() string { return "mgmt.Loopback{[REDACTED]}" }

func decodeB64(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	e := *asAPIError(err)
	if e.DocURL == "" {
		e.DocURL = DocBase + e.Code
	}
	e.TraceID = r.Header.Get("Tw-Trace-ID")
	if e.TraceID == "" {
		e.TraceID = traceID()
	}
	if e.Status == 0 {
		e.Status = 500
	}
	sli.apiError(e.Status, e.Code) // metrics_sli.go
	if e.Code == "identity_pending" {
		// limits.md#identity-pending-retry-after
		w.Header().Set("Retry-After", "1")
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	w.Header().Set("Tw-Error", e.Code)
	if htmlErrPage(r) { // a browser on /, /ui: errors_html.go
		writeErrHTML(w, &e)
		return
	}
	writeJSON(w, e.Status, e)
}

func readJSON(r *http.Request, v any) error {
	// limits.md#mgmt-body
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<20))
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errf(400, "bad_request", "request body exceeds %d bytes", mbe.Limit)
		}
		return errf(400, "bad_request", "invalid JSON: %v", err)
	}
	return nil
}

// role gates.
const (
	roleHost  = 1 << iota // hostd endpoints
	roleAdmin             // CLI endpoints
)

// roleApprover: the approvals routes, for a tailnet identity holding
// github.com/rosskukulinski/tailworks/cap/approve (approvals.go).
const roleApprover = roleAdmin << 1

func (s *Server) allowed(p Principal, roles int) bool {
	switch p.Kind {
	case "local":
		return true
	case "host":
		return roles&roleHost != 0
	case "user":
		if roles&roleApprover != 0 && isApprover(p) {
			return true
		}
		if roles&roleAdmin == 0 {
			return false
		}
		return slices.Contains(p.Caps, AdminCap) || slices.Contains(s.Admins, p.Login)
	}
	return false
}

// hostOf names the calling host: tsnet hosts by WhoIs binding; local
// callers by the Tw-Host-ID header or ?host= ("" if neither).
func hostOf(r *http.Request) string {
	p := principalOf(r.Context())
	if p.Kind == "host" {
		return p.HostID
	}
	if h := r.Header.Get("Tw-Host-ID"); h != "" {
		return h
	}
	return r.URL.Query().Get("host")
}

// WhoAmI is GET /v1/whoami.
type WhoAmI struct {
	Kind   string   `json:"kind"`
	Login  string   `json:"login,omitempty"`
	NodeID string   `json:"nodeID,omitempty"`
	Tags   []string `json:"tags,omitempty"`

	// whoami_tenants.go: the caller's tailnet, the tenants it can act in
	// without knowing their IDs, and its github.com/rosskukulinski/tailworks/cap/approve grants.
	Tailnet       string         `json:"tailnet,omitempty"`
	Tenants       []WhoAmITenant `json:"tenants"`
	ApproveGrants []ApproveGrant `json:"approveGrants"`

	HostID string   `json:"hostID,omitempty"`
	Admin  bool     `json:"admin"`
	Actor  string   `json:"actor"`
	Mgmt   SelfInfo `json:"mgmt"`

	// What the caller may do besides admin (`tw whoami`): the
	// github.com/rosskukulinski/tailworks/cap/* capabilities it holds toward mgmt, whether it may
	// decide Workflow approvals, and the MCP tools /mcp lets it call.
	Caps     []string `json:"caps"`
	Approver bool     `json:"approver"`
	MCPTools []string `json:"mcpTools"`

	// tenantscope.go: the caller's valid github.com/rosskukulinski/tailworks/cap/tenant-admin values,
	// and why any others grant nothing.
	TenantGrants        []TenantGrant `json:"tenantGrants"`
	InvalidTenantGrants []string      `json:"invalidTenantGrants,omitempty"`
}

// ---- listeners ----

// ListenUnix listens on a unix socket (0600 in a 0700 dir) and only accepts
// connections whose peer uid is ours.
func ListenUnix(path string) (net.Listener, error) {
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		return nil, err
	}
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	// Sandboxed workloads (Linux: procsb) are refused too, even with our
	// uid: on kernels whose Landlock can't refuse unix-socket connects
	// (ABI < 9), this is what keeps tenant code off the admin API.
	// shutconn (#784): tw up's mgmt shares its process with hostd's children.
	return shutconn.Listener(procsb.Guard(&uidListener{Listener: ln, uid: strconv.Itoa(os.Getuid())}, nil)), nil
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

type uidListener struct {
	net.Listener
	uid string
}

func (l *uidListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		cr, err := peercred.Get(c)
		if err == nil {
			if uid, ok := cr.UserID(); ok && uid == l.uid {
				return c, nil
			}
		}
		c.Close() // wrong uid or no creds: refuse
	}
}

// HostTokenHeader carries the per-host bearer token on the unix socket
// (RT-03). Same-uid peercred alone admits nobody: every request, host or
// admin, must present the token mgmt minted into the host's token file.
const HostTokenHeader = "Tw-Host-Token"

// LocalHandler wraps h for the unix socket: a request becomes the "local"
// principal only if it carries HostTokenHeader equal to token (constant
// time). An empty token fails closed: nothing is admitted.
func LocalHandler(h http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(HostTokenHeader)
		if token == "" {
			writeErr(w, r, errf(503, "host_token_unconfigured", "tw-mgmt has no host token configured (-host-token-file); the unix socket admits nobody"))
			return
		}
		if got == "" {
			writeErr(w, r, errf(401, "host_token_required", "missing %s (tw-mgmt's unix socket needs the per-host token from the token file)", HostTokenHeader))
			return
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeErr(w, r, errf(403, "host_token_invalid", "%s does not match this tw-mgmt's token", HostTokenHeader))
			return
		}
		h.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), Principal{Kind: "local"})))
	})
}

// LoadOrCreateHostToken reads the per-host token file (0600; 64 hex chars),
// creating it (and its 0700 directory) if missing. With rotate, a fresh
// token replaces any existing one. The token is never logged.
func LoadOrCreateHostToken(path string, rotate bool) (string, error) {
	if !rotate {
		if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) == 64 {
			if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
				return "", fmt.Errorf("host token %s must be mode 0600 (is %v)", path, st.Mode().Perm())
			}
			return strings.TrimSpace(string(b)), nil
		}
	}
	tok := NewHostToken()
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return tok, nil
}

// NewHostToken returns a fresh 256-bit token as 64 hex characters.
func NewHostToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ReadHostToken reads a token file written by LoadOrCreateHostToken ("" if absent).
func ReadHostToken(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// WhoIsInfo is what WhoIs tells mgmt about a tailnet caller.
type WhoIsInfo struct {
	NodeID string   // stable node ID
	Name   string   // MagicDNS name
	Tags   []string // tagged nodes
	Login  string   // UserProfile.LoginName (tagged nodes: "tagged-devices")
	Caps   []string // app capabilities the caller holds toward mgmt (CapMap keys)

	// CapValues are the CapMap values per capability (MCPCap's tools).
	CapValues map[string][]json.RawMessage
}

// WhoIsFunc resolves a tailnet caller (tsnet LocalClient.WhoIs).
type WhoIsFunc func(ctx context.Context, remoteAddr string) (WhoIsInfo, error)

// browserGuard refuses cross-site browser requests (CSRF / DNS rebinding
// against the admin UI). A request is browser-originated when it carries
// Sec-Fetch-Mode or Origin; CLI and hostd clients send neither and are
// never affected. For a browser-originated request that is not GET, HEAD
// or OPTIONS:
//   - Sec-Fetch-Site, if present, must be same-origin or none;
//   - Origin, if present, must name the request's own Host, and that
//     host must be one of mgmt's own names (hosts; hostguard.go);
//   - a /v1 mutation must carry X-Tw-UI: 1 (the custom header forces a
//     CORS preflight, which mgmt never answers, so cross-origin JavaScript
//     cannot reach the handler at all). The admin UI itself no longer
//     sends it: its browser side only POSTs forms to /ui/..., and the UI
//     makes the /v1 call server-side.
//
// Refusals are 403 forbidden "cross-site request refused": the spec's
// ErrorCode enum is closed, so no cross_site_request code is minted.
func browserGuard(hosts *HostAllowlist, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			h.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if r.Header.Get("Sec-Fetch-Mode") == "" && origin == "" {
			h.ServeHTTP(w, r) // not a browser
			return
		}
		refuse := func(why string) {
			writeErr(w, r, errf(403, "forbidden", "cross-site request refused: %s", why))
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			refuse("Sec-Fetch-Site " + site)
			return
		}
		if origin != "" {
			u, err := url.Parse(origin)
			if err != nil || origin == "null" || u.Host == "" || !strings.EqualFold(u.Host, r.Host) || !hosts.Allowed(u.Host) {
				refuse("Origin " + origin + " is not this host (" + r.Host + ")")
				return
			}
		}
		if r.URL.Path == MCPPath {
			refuse("browsers may not call the MCP server")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") && r.Header.Get("X-Tw-UI") != "1" {
			refuse("browser mutations of /v1 need the X-Tw-UI header (use the admin UI)")
			return
		}
		h.ServeHTTP(w, r)
	})
}

// TailnetHandler authenticates tailnet callers by WhoIs (ADR-026):
//   - tag:tw-host nodes are hosts, bound to the hostID they registered with;
//   - callers holding AdminCap (granted to tag:tw-mgmt; autogroup:admin
//     members get it from the base snippet) or listed in Admins are admins,
//     whether users or tagged nodes;
//   - everyone else is refused with 403 not_admin and the grant to add.
func (s *Server) TailnetHandler(whois WhoIsFunc, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Hosts.guard(w, r) { // DNS rebinding (hostguard.go)
			return
		}
		wi, err := whois(r.Context(), r.RemoteAddr)
		if err != nil {
			writeErr(w, r, errf(401, "no_identity", "WhoIs failed for %s", r.RemoteAddr))
			return
		}
		p := Principal{NodeID: wi.NodeID, Tags: wi.Tags, Caps: wi.Caps, CapValues: wi.CapValues, Name: wi.Name}
		switch {
		case s.Self.NodeID != "" && wi.NodeID == s.Self.NodeID:
			// mgmt's own node: the operator console on the host machine
			// (the tailworks CLI dials through the node's loopback proxy, so the
			// connection carries mgmt's identity). Local admin, like the
			// local-dev socket, but over the tsnet listener.
			p.Kind = "local"
			p.Login = "operator"
		case slices.Contains(wi.Tags, HostTag):
			p.Kind = "host"
			if hst, err := s.M.store.HostByNodeID(r.Context(), wi.NodeID); err == nil { // one indexed read, not every host (#898)
				p.HostID = hst.ID
			}
			registerOrProbe := (r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/hosts/") && strings.Count(r.URL.Path, "/") == 3) ||
				(r.Method == http.MethodGet && (r.URL.Path == "/v1/healthz" || r.URL.Path == "/v1/whoami"))
			if p.HostID == "" && !registerOrProbe {
				writeErr(w, r, errf(403, "host_not_registered", "node %s (%s) has not registered; PUT /v1/hosts/{id} first", wi.NodeID, HostTag))
				return
			}
		default:
			p.Kind = "user"
			p.Login = wi.Login
			if len(wi.Tags) > 0 {
				p.Login = wi.Tags[0]
			}
			if !s.allowed(p, roleAdmin) && r.URL.Path == MCPPath && slices.Contains(wi.Caps, MCPCap) {
				p.Kind = "mcp" // MCPCap without AdminCap: /mcp only (mcp.go)
			} else if !s.allowed(p, roleAdmin|roleApprover) && !s.holdsTenantAdminCap(p) { // tenantscope.go
				who := wi.Login
				src := wi.Login
				if len(wi.Tags) > 0 {
					who = "node " + strings.TrimSuffix(wi.Name, ".") + " " + fmt.Sprint(wi.Tags)
					src = wi.Tags[0]
				}
				e := errf(403, "not_admin", "%s is not a tailworks admin: no %s capability from a grant to %s (and not in -admins)", who, AdminCap, MgmtTag)
				e.Snippet = AdminGrantSnippet(src)
				if src == "" {
					e.Snippet = AdminGrantSnippet("autogroup:admin")
				}
				e.Missing = map[string]any{"src": src, "dst": MgmtTag, "cap": AdminCap}
				if r.URL.Path == MCPPath {
					e.Message = fmt.Sprintf("%s may not use tailworks' MCP server: no %s (or %s) capability from a grant to %s", who, MCPCap, AdminCap, MgmtTag)
					e.Snippet = MCPGrantSnippet(src)
					if src == "" {
						e.Snippet = MCPGrantSnippet("autogroup:admin")
					}
					e.Missing["cap"] = MCPCap
				}
				writeErr(w, r, e)
				return
			}
		}
		h.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}
