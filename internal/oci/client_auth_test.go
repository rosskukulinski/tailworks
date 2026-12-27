package oci

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// authRegistry is an upstream that wants a bearer token: /v2/ answers 401
// with challenge until a request carries "Bearer <want>", and /token hands
// out tokenBody with tokenStatus.
type authRegistry struct {
	srv *httptest.Server
	// "$SRV" in challenge is replaced by the server's origin.
	challenge   string
	want        string
	tokenStatus int
	tokenBody   string

	mu       sync.Mutex
	auths    []string      // Authorization of each /v2/ request, in order
	bodies   []string      // body of each /v2/ request
	tokens   []url.Values  // query of each /token request
	tokenHdr []http.Header // headers of each /token request
}

const manifestBody = `{"schemaVersion":2,"mediaType":"` + MediaTypeIndex + `","manifests":[]}`

func newAuthRegistry(t *testing.T, r *authRegistry) (*authRegistry, *Client) {
	t.Helper()
	if r.tokenStatus == 0 {
		r.tokenStatus = 200
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.tokens = append(r.tokens, req.URL.Query())
		r.tokenHdr = append(r.tokenHdr, req.Header.Clone())
		w.WriteHeader(r.tokenStatus)
		io.WriteString(w, r.tokenBody)
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.auths = append(r.auths, req.Header.Get("Authorization"))
		r.bodies = append(r.bodies, string(b))
		if r.want == "" || req.Header.Get("Authorization") != "Bearer "+r.want {
			w.Header().Set("WWW-Authenticate", strings.ReplaceAll(r.challenge, "$SRV", r.srv.URL))
			w.WriteHeader(401)
			io.WriteString(w, `{"errors":[{"code":"UNAUTHORIZED","message":"authentication required"}]}`)
			return
		}
		if req.Method == "PUT" {
			w.WriteHeader(201)
			return
		}
		w.Header().Set("Content-Type", MediaTypeIndex)
		io.WriteString(w, manifestBody)
	})
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	return r, &Client{Base: r.srv.URL, HTTP: r.srv.Client()}
}

const hubChallenge = `Bearer realm="$SRV/token",service="registry.docker.io",scope="repository:library/debian:pull"`

func TestClientBearerChallenge(t *testing.T) {
	r, c := newAuthRegistry(t, &authRegistry{challenge: hubChallenge, want: "tok1", tokenBody: `{"token":"tok1","access_token":"ignored"}`})
	c.Edit = func(req *http.Request) { req.Header.Set("X-Tw-Host", "h1") }
	ctx := context.Background()
	b, mt, d, err := c.GetManifest(ctx, "library/debian", "12")
	if err != nil || string(b) != manifestBody || mt != MediaTypeIndex || d != Digest([]byte(manifestBody)) {
		t.Fatalf("GetManifest: %q %q %q %v", b, mt, d, err)
	}
	if want := []string{"", "Bearer tok1"}; !reflect.DeepEqual(r.auths, want) {
		t.Errorf("Authorization headers %q, want %q", r.auths, want)
	}
	if want := (url.Values{"service": {"registry.docker.io"}, "scope": {"repository:library/debian:pull"}}); len(r.tokens) != 1 || !reflect.DeepEqual(r.tokens[0], want) {
		t.Errorf("token requests %v, want one with %v", r.tokens, want)
	}
	// Edit's headers (tailworks' own identity) are for the registry, not for the realm it names.
	if h := r.tokenHdr[0].Get("X-Tw-Host"); h != "" {
		t.Errorf("the token endpoint got Edit's header %q", h)
	}

	// The same repo reuses the token: no second challenge.
	if _, _, _, err := c.GetManifest(ctx, "library/debian", "13"); err != nil {
		t.Fatal(err)
	}
	if len(r.tokens) != 1 || len(r.auths) != 3 || r.auths[2] != "Bearer tok1" {
		t.Errorf("second pull: %d token requests, Authorization %q", len(r.tokens), r.auths)
	}
	// Another repo doesn't get this one's token: it has its own challenge.
	if _, _, _, err := c.GetManifest(ctx, "library/alpine", "3"); err != nil {
		t.Fatal(err)
	}
	if len(r.tokens) != 2 || r.auths[3] != "" {
		t.Errorf("other repo: %d token requests, Authorization %q", len(r.tokens), r.auths)
	}
}

// An expired token is challenged again and replaced.
func TestClientBearerRefresh(t *testing.T) {
	r, c := newAuthRegistry(t, &authRegistry{challenge: hubChallenge, want: "tok2", tokenBody: `{"token":"tok2"}`})
	c.tokens = map[string]string{"a/b": "expired"}
	if _, _, _, err := c.GetManifest(context.Background(), "a/b", "1"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Bearer expired", "Bearer tok2"}; !reflect.DeepEqual(r.auths, want) {
		t.Errorf("Authorization headers %q, want %q", r.auths, want)
	}
}

// The retry after a challenge sends the whole body again.
func TestClientBearerRetrySendsBody(t *testing.T) {
	r, c := newAuthRegistry(t, &authRegistry{challenge: hubChallenge, want: "tok", tokenBody: `{"token":"tok"}`})
	d, err := c.PutManifest(context.Background(), "a/b", "1", MediaTypeIndex, []byte(manifestBody))
	if err != nil || d != Digest([]byte(manifestBody)) {
		t.Fatalf("PutManifest: %q %v", d, err)
	}
	if want := []string{manifestBody, manifestBody}; !reflect.DeepEqual(r.bodies, want) {
		t.Errorf("bodies %q", r.bodies)
	}
}

func TestClientBearerTokenRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		challenge, tokenBody string
		ping                 bool // GET /v2/ (no repo) instead of a manifest
		want                 url.Values
	}{
		"access_token":     {challenge: hubChallenge, tokenBody: `{"access_token":"tok"}`, want: url.Values{"service": {"registry.docker.io"}, "scope": {"repository:library/debian:pull"}}},
		"default scope":    {challenge: `Bearer realm="$SRV/token",service="ghcr.io"`, want: url.Values{"service": {"ghcr.io"}, "scope": {"repository:a/b:pull"}}},
		"no service":       {challenge: `Bearer realm="$SRV/token"`, want: url.Values{"scope": {"repository:a/b:pull"}}},
		"realm with query": {challenge: `Bearer realm="$SRV/token?account=x",service="s"`, want: url.Values{"account": {"x"}, "service": {"s"}, "scope": {"repository:a/b:pull"}}},
		"lower-case":       {challenge: `bearer realm="$SRV/token"`, want: url.Values{"scope": {"repository:a/b:pull"}}},
		"unquoted":         {challenge: `Bearer realm=$SRV/token,service=s`, want: url.Values{"service": {"s"}, "scope": {"repository:a/b:pull"}}},
		"ping, no scope":   {challenge: `Bearer realm="$SRV/token",service="s"`, ping: true, want: url.Values{"service": {"s"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.tokenBody == "" {
				tc.tokenBody = `{"token":"tok"}`
			}
			r, c := newAuthRegistry(t, &authRegistry{challenge: tc.challenge, want: "tok", tokenBody: tc.tokenBody})
			var err error
			if tc.ping {
				err = c.Ping(context.Background())
			} else {
				_, _, _, err = c.GetManifest(context.Background(), "a/b", "1")
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(r.tokens) != 1 || !reflect.DeepEqual(r.tokens[0], tc.want) {
				t.Errorf("token requests %v, want one with %v", r.tokens, tc.want)
			}
		})
	}
}

func TestClientBearerErrors(t *testing.T) {
	const ok = `{"token":"tok"}`
	for name, tc := range map[string]struct {
		challenge   string
		tokenStatus int
		tokenBody   string
		status      int // the *Error's status; 0: some other error
		tokens      int // requests that reach the token endpoint
	}{
		"basic scheme":     {`Basic realm="$SRV/token"`, 200, ok, 401, 0},
		"no challenge":     {``, 200, ok, 401, 0},
		"no realm":         {`Bearer service="s"`, 200, ok, 401, 0},
		"empty realm":      {`Bearer realm="",service="s"`, 200, ok, 401, 0},
		"unparsable realm": {`Bearer realm="http://[::1/token"`, 200, ok, 0, 0},
		"realm not http":   {`Bearer realm="file:///etc/passwd"`, 200, ok, 0, 0},
		"token refused":    {hubChallenge, 403, ok, 403, 1},
		"empty token":      {hubChallenge, 200, `{"token":"","access_token":""}`, 0, 1},
		"no token":         {hubChallenge, 200, `{}`, 0, 1},
		"token not JSON":   {hubChallenge, 200, `<html>`, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			r, c := newAuthRegistry(t, &authRegistry{challenge: tc.challenge, want: "tok", tokenStatus: tc.tokenStatus, tokenBody: tc.tokenBody})
			_, _, _, err := c.GetManifest(context.Background(), "a/b", "1")
			if err == nil {
				t.Fatal("GetManifest succeeded")
			}
			var e *Error
			if errors.As(err, &e) != (tc.status != 0) || e != nil && e.Status != tc.status {
				t.Errorf("error %v, want registry status %d", err, tc.status)
			}
			if len(r.auths) != 1 || len(r.tokens) != tc.tokens {
				t.Errorf("%d registry and %d token requests, want 1 and %d", len(r.auths), len(r.tokens), tc.tokens)
			}
			if len(c.tokens) != 0 {
				t.Errorf("cached %v after a failure", c.tokens)
			}
		})
	}
}

// A registry that refuses the token it asked for is not asked a third time.
func TestClientBearerSecond401(t *testing.T) {
	r, c := newAuthRegistry(t, &authRegistry{challenge: hubChallenge, tokenBody: `{"token":"tok"}`})
	err := c.Ping(context.Background())
	var e *Error
	if !errors.As(err, &e) || e.Status != 401 || e.Code != "UNAUTHORIZED" || e.Message != "authentication required" {
		t.Errorf("error %v, want the registry's own 401", err)
	}
	if len(r.auths) != 2 || len(r.tokens) != 1 {
		t.Errorf("%d registry and %d token requests, want 2 and 1", len(r.auths), len(r.tokens))
	}
}

func TestParseChallenge(t *testing.T) {
	for _, tc := range []struct {
		in     string
		scheme string
		params map[string]string
	}{
		{``, "", map[string]string{}},
		{`Bearer`, "Bearer", map[string]string{}},
		{`Negotiate dG9rZW4`, "Negotiate", map[string]string{}},
		{`  Bearer realm="r"  `, "Bearer", map[string]string{"realm": "r"}},
		{`Bearer realm="r", service="s" , scope="a:b:pull,push"`, "Bearer", map[string]string{"realm": "r", "service": "s", "scope": "a:b:pull,push"}},
		{`Bearer realm=r,service=s`, "Bearer", map[string]string{"realm": "r", "service": "s"}},
		{`Bearer realm="",service="a=b"`, "Bearer", map[string]string{"realm": "", "service": "a=b"}},
		{`Bearer realm="unterminated,service=s`, "Bearer", map[string]string{"realm": "unterminated,service=s"}},
		{`Bearer realm="`, "Bearer", map[string]string{"realm": ""}},
		{`Bearer realm="r",junk`, "Bearer", map[string]string{"realm": "r"}},
		{`Bearer realm="r",,, ,service="s"`, "Bearer", map[string]string{"realm": "r", "service": "s"}},
	} {
		scheme, params := parseChallenge(tc.in)
		if scheme != tc.scheme || !reflect.DeepEqual(params, tc.params) {
			t.Errorf("parseChallenge(%q) = %q %q, want %q %q", tc.in, scheme, params, tc.scheme, tc.params)
		}
	}
}

func TestRegistryBase(t *testing.T) {
	for _, tc := range []struct {
		host     string
		insecure bool
		want     string
	}{
		{"docker.io", false, "https://registry-1.docker.io"},
		{"ghcr.io", false, "https://ghcr.io"},
		{"localhost:5000", false, "https://localhost:5000"},
		{"localhost:5000", true, "http://localhost:5000"},
	} {
		if got := RegistryBase(tc.host, tc.insecure); got != tc.want {
			t.Errorf("RegistryBase(%q, %v) = %q, want %q", tc.host, tc.insecure, got, tc.want)
		}
	}
}

func TestPing(t *testing.T) {
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v2/" {
			t.Errorf("Ping sent %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(status)
		if status != 200 {
			io.WriteString(w, "down\n")
		}
	}))
	c := &Client{Base: srv.URL, HTTP: srv.Client()}
	if err := c.Ping(context.Background()); err != nil {
		t.Errorf("Ping: %v", err)
	}
	status = 503
	var e *Error
	if err := c.Ping(context.Background()); !errors.As(err, &e) || e.Status != 503 || e.Message != "down" {
		t.Errorf("Ping of a 503: %v", err)
	}
	srv.Close()
	if err := c.Ping(context.Background()); err == nil {
		t.Error("Ping of a closed server succeeded")
	}
}
