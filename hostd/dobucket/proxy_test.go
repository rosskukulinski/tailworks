package dobucket

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/r2"
)

var bucketCreds = r2.Credentials{AccessKeyID: "REALKEY", SecretAccessKey: "real-secret"}

// upstream is a fake bucket: it checks the bucket's signature and keeps
// objects in memory. stall holds every request until released.
type upstream struct {
	srv   *httptest.Server
	mu    sync.Mutex
	objs  map[string][]byte
	seen  []string
	hdr   http.Header // the last request's headers
	fail  int         // answer this status to everything when non-zero
	stall chan struct{}
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{objs: map[string][]byte{}}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r2.VerifyV4(r, bucketCreds, "eu-test-1"); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		u.mu.Lock()
		u.seen = append(u.seen, r.Method+" "+r.URL.RequestURI())
		u.hdr = r.Header.Clone()
		fail, stall := u.fail, u.stall
		u.mu.Unlock()
		if stall != nil {
			select {
			case <-stall:
			case <-r.Context().Done():
				return
			}
		}
		if fail != 0 {
			w.WriteHeader(fail)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/bkt/")
		u.mu.Lock()
		defer u.mu.Unlock()
		switch r.Method {
		case "PUT":
			b, _ := io.ReadAll(r.Body)
			u.objs[key] = b
			w.Header().Set("ETag", `"e1"`)
		case "GET":
			if r.URL.Path == "/bkt" || r.URL.Path == "/bkt/" {
				io.WriteString(w, "<ListBucketResult></ListBucketResult>")
				return
			}
			b, ok := u.objs[key]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Write(b)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func testConfig(t *testing.T, up *upstream) *Config {
	t.Helper()
	dir := t.TempDir()
	cf := filepath.Join(dir, "creds")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=REALKEY\nAWS_SECRET_ACCESS_KEY=real-secret\n"), 0o600)
	f := Flags{Bucket: "s3://bkt/tw/do", Endpoint: up.srv.URL, Region: "eu-test-1", Credentials: cf, TimeDivisor: 1}
	c, err := f.Open(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// call sends a request to the proxy signed as workerd would (with the
// proxy's credentials).
func call(t *testing.T, p *Proxy, c r2.Credentials, method, path string, q url.Values, body string) *http.Response {
	t.Helper()
	return callH(t, p, c, method, path, q, body, nil)
}

// callH is call with extra request headers (signed, as workerd signs every
// x-amz-* header).
func callH(t *testing.T, p *Proxy, c r2.Credentials, method, path string, q url.Values, body string, h http.Header) *http.Response {
	t.Helper()
	u := p.Endpoint() + r2.EscapePath(path)
	if q != nil {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, u, rd)
	for k, vs := range h {
		req.Header[k] = vs
	}
	r2.SignV4(req, c, p.Region(), r2.UnsignedPayload, time.Now())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestProxyForwardsInScopeAndResigns(t *testing.T) {
	up := newUpstream(t)
	c := testConfig(t, up)
	scope, err := c.Scope("tn_1", "app")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Listen(c, scope)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Bucket() != "s3://bkt/tw/do/tn_1/app" {
		t.Fatalf("Bucket() = %q", p.Bucket())
	}
	if p.Credentials().AccessKeyID == bucketCreds.AccessKeyID || p.Credentials().SecretAccessKey == bucketCreds.SecretAccessKey {
		t.Fatal("the proxy hands out the bucket's own credentials")
	}
	key := "/bkt/tw/do/tn_1/app/v1/do/ns/abc/own.json"
	if r := call(t, p, p.Credentials(), "PUT", key, nil, `{"epoch":1}`); r.StatusCode != 200 || r.Header.Get("ETag") != `"e1"` {
		t.Fatalf("PUT: %d %v", r.StatusCode, r.Header)
	}
	r := call(t, p, p.Credentials(), "GET", key, nil, "")
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || string(b) != `{"epoch":1}` {
		t.Fatalf("GET: %d %s", r.StatusCode, b)
	}
	if r := call(t, p, p.Credentials(), "GET", "/bkt", url.Values{"list-type": {"2"}, "prefix": {"tw/do/tn_1/app/v1/"}}, ""); r.StatusCode != 200 {
		t.Fatalf("LIST in scope: %d", r.StatusCode)
	}
	if err := p.Probe(context.Background()); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if ok, _, _ := p.Health(); ok.IsZero() {
		t.Fatal("Health: no success recorded")
	}
}

func TestProxyRefusesOutsideScope(t *testing.T) {
	up := newUpstream(t)
	c := testConfig(t, up)
	p, err := Listen(c, "tw/do/tn_1/app")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, tc := range []struct {
		name, method, path string
		q                  url.Values
		creds              r2.Credentials
	}{
		{"other workload", "GET", "/bkt/tw/do/tn_1/app2/v1/x", nil, p.Credentials()},
		{"other tenant", "PUT", "/bkt/tw/do/tn_2/app/v1/x", nil, p.Credentials()},
		{"scope without slash", "GET", "/bkt/tw/do/tn_1/app", nil, p.Credentials()},
		{"dot-dot", "GET", "/bkt/tw/do/tn_1/app/../app2/x", nil, p.Credentials()},
		{"other bucket", "GET", "/other/tw/do/tn_1/app/v1/x", nil, p.Credentials()},
		{"list outside", "GET", "/bkt", url.Values{"list-type": {"2"}, "prefix": {"tw/do/"}}, p.Credentials()},
		{"delete bucket", "DELETE", "/bkt", nil, p.Credentials()},
		{"the bucket's own credentials", "GET", "/bkt/tw/do/tn_1/app/v1/x", nil, bucketCreds},
		{"wrong secret", "GET", "/bkt/tw/do/tn_1/app/v1/x", nil, r2.Credentials{AccessKeyID: p.Credentials().AccessKeyID, SecretAccessKey: "guess"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if r := call(t, p, tc.creds, tc.method, tc.path, tc.q, ""); r.StatusCode != 403 {
				t.Fatalf("%s %s: %d, want 403", tc.method, tc.path, r.StatusCode)
			}
		})
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if len(up.seen) != 0 {
		t.Fatalf("refused requests reached the bucket: %v", up.seen)
	}
}

// TestProxyRefusesBucketTricks: the proxy signs with the bucket's own
// credentials, which reach every tenant's prefix, so nothing may make the
// bucket act outside the workload's scope on its behalf (server-side
// copies), widen access (ACLs, policies), or use an S3 call workerd's
// cluster client doesn't make. Each is refused with 403 before the bucket
// sees it.
func TestProxyRefusesBucketTricks(t *testing.T) {
	up := newUpstream(t)
	c := testConfig(t, up)
	p, err := Listen(c, "tw/do/tn_1/app")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const own = "/bkt/tw/do/tn_1/app/v1/x"
	other := "bkt/tw/do/tn_2/app/v1/do/ns/abc/snapshot/1/1"
	list := func(kv ...string) url.Values {
		q := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			q.Set(kv[i], kv[i+1])
		}
		return q
	}
	for _, tc := range []struct {
		name, method, path string
		q                  url.Values
		h                  http.Header
	}{
		{"copy-source PUT naming another scope", "PUT", own, nil, http.Header{"X-Amz-Copy-Source": {other}}},
		{"copy-source-range", "PUT", own, nil, http.Header{"X-Amz-Copy-Source": {other}, "X-Amz-Copy-Source-Range": {"bytes=0-99"}}},
		{"UploadPartCopy", "PUT", own, list("partNumber", "1", "uploadId", "u1"), http.Header{"X-Amz-Copy-Source": {other}}},
		{"multipart begin", "POST", own, list("uploads", ""), nil},
		{"multipart part", "PUT", own, list("partNumber", "1", "uploadId", "u1"), nil},
		{"?acl on a key", "PUT", own, list("acl", ""), nil},
		{"x-amz-acl on a PUT", "PUT", own, nil, http.Header{"X-Amz-Acl": {"public-read"}}},
		{"x-amz-grant-read on a PUT", "PUT", own, nil, http.Header{"X-Amz-Grant-Read": {"uri=http://acs.amazonaws.com/groups/global/AllUsers"}}},
		{"x-amz-tagging on a PUT", "PUT", own, nil, http.Header{"X-Amz-Tagging": {"a=b"}}},
		{"x-amz-website-redirect-location", "PUT", own, nil, http.Header{"X-Amz-Website-Redirect-Location": {"/x"}}},
		{"SSE-C", "GET", own, nil, http.Header{"X-Amz-Server-Side-Encryption-Customer-Algorithm": {"AES256"}}},
		{"?policy on the bucket", "GET", "/bkt", list("policy", "", "list-type", "2", "prefix", "tw/do/tn_1/app/"), nil},
		{"?acl on the bucket", "GET", "/bkt", list("acl", "", "list-type", "2", "prefix", "tw/do/tn_1/app/"), nil},
		{"listing without list-type=2", "GET", "/bkt", list("prefix", "tw/do/tn_1/app/"), nil},
		{"ListObjects v1", "GET", "/bkt", list("list-type", "1", "prefix", "tw/do/tn_1/app/"), nil},
		{"versions listing", "GET", "/bkt", list("versions", "", "list-type", "2", "prefix", "tw/do/tn_1/app/"), nil},
		{"HEAD bucket", "HEAD", "/bkt", nil, nil},
		{"unknown query parameter on a key", "GET", own, list("versionId", "v1"), nil},
		{"key with a backslash", "GET", "/bkt/tw/do/tn_1/app/v1/a\\b", nil, nil},
		{"key exactly <scope>/..", "GET", "/bkt/tw/do/tn_1/app/..", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := callH(t, p, p.Credentials(), tc.method, tc.path, tc.q, "", tc.h)
			b, _ := io.ReadAll(r.Body)
			if r.StatusCode != 403 {
				t.Fatalf("%s %s %v %v: %d, want 403", tc.method, tc.path, tc.q, tc.h, r.StatusCode)
			}
			if strings.Contains(string(b), "sigv4") {
				t.Fatalf("refused for its signature, not by the allowlist: %s", b)
			}
			t.Logf("refused: %s", b)
		})
	}
	up.mu.Lock()
	seen := up.seen
	up.mu.Unlock()
	if len(seen) != 0 {
		t.Fatalf("refused requests reached the bucket: %v", seen)
	}

	// What workerd sends passes: a conditional PUT with metadata, a ranged
	// GET, and a full ListObjectsV2. Other headers are not forwarded.
	r := callH(t, p, p.Credentials(), "PUT", own, nil, "x", http.Header{"If-None-Match": {"*"}, "Content-Type": {"application/octet-stream"},
		"X-Amz-Meta-Tw": {"1"}, "X-Forwarded-For": {"10.0.0.1"}})
	if r.StatusCode != 200 {
		t.Fatalf("conditional PUT: %d", r.StatusCode)
	}
	up.mu.Lock()
	h := up.hdr
	up.mu.Unlock()
	if h.Get("If-None-Match") != "*" || h.Get("X-Amz-Meta-Tw") != "1" || h.Get("Content-Type") != "application/octet-stream" || h.Get("X-Forwarded-For") != "" {
		t.Fatalf("forwarded headers: %v", h)
	}
	if r := callH(t, p, p.Credentials(), "GET", own, nil, "", http.Header{"Range": {"bytes=0-0"}}); r.StatusCode != 200 {
		t.Fatalf("ranged GET: %d", r.StatusCode)
	}
	if r := call(t, p, p.Credentials(), "GET", "/bkt", list("list-type", "2", "prefix", "tw/do/tn_1/app/v1/", "max-keys", "1000",
		"start-after", "tw/do/tn_1/app/v1/a", "delimiter", "/", "continuation-token", "tok"), ""); r.StatusCode != 200 {
		t.Fatalf("ListObjectsV2: %d", r.StatusCode)
	}
}

func TestProxyHealthAndClose(t *testing.T) {
	up := newUpstream(t)
	c := testConfig(t, up)
	p, err := Listen(c, "tw/do/tn_1/app")
	if err != nil {
		t.Fatal(err)
	}
	up.mu.Lock()
	up.fail = 503
	up.mu.Unlock()
	if r := call(t, p, p.Credentials(), "GET", "/bkt/tw/do/tn_1/app/v1/x", nil, ""); r.StatusCode != 503 {
		t.Fatalf("status %d, want the bucket's 503", r.StatusCode)
	}
	if _, bad, why := p.Health(); bad.IsZero() || !strings.Contains(why, "503") {
		t.Fatalf("Health after a 503: %v %q", bad, why)
	}
	if err := p.Probe(context.Background()); err == nil {
		t.Fatal("Probe passed against a failing bucket")
	}

	// A request in flight when the proxy closes is cancelled.
	up.mu.Lock()
	up.fail, up.stall = 0, make(chan struct{})
	up.mu.Unlock()
	defer close(up.stall)
	done := make(chan int, 1)
	go func() {
		u := p.Endpoint() + "/bkt/tw/do/tn_1/app/v1/late"
		req, _ := http.NewRequest("PUT", u, strings.NewReader("late frame"))
		r2.SignV4(req, p.Credentials(), p.Region(), r2.UnsignedPayload, time.Now())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	time.Sleep(200 * time.Millisecond)
	p.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a request in flight outlived Close")
	}
	up.mu.Lock()
	_, stored := up.objs["tw/do/tn_1/app/v1/late"]
	up.mu.Unlock()
	if stored {
		t.Fatal("the late upload was stored after Close")
	}
}

func TestFlags(t *testing.T) {
	if c, err := (&Flags{TimeDivisor: 1}).Open(os.Getenv); c != nil || err != nil {
		t.Fatalf("no -do-bucket: %v %v", c, err)
	}
	env := map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s"}
	getenv := func(k string) string { return env[k] }
	c, err := (&Flags{Bucket: "s3://my-bucket", Region: "auto", TimeDivisor: 1}).Open(getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Prefix != "" || c.Endpoint.String() != "https://s3.auto.amazonaws.com" {
		t.Fatalf("defaults: %+v %s", c, c.Endpoint)
	}
	if s, _ := c.Scope("tn_1", "w"); s != "tn_1/w" {
		t.Fatalf("scope %q", s)
	}
	for _, bad := range []Flags{
		{Bucket: "gs://b", TimeDivisor: 1},
		{Bucket: "s3://B_ad", TimeDivisor: 1},
		{Bucket: "s3://bkt/a/../b", TimeDivisor: 1},
		{Bucket: "s3://bkt", Endpoint: "ftp://x", TimeDivisor: 1},
		{Bucket: "s3://bkt", Endpoint: "https://x/path", TimeDivisor: 1},
		{Bucket: "s3://bkt", TimeDivisor: 0},
		{Endpoint: "https://x", TimeDivisor: 1},
	} {
		if _, err := bad.Open(getenv); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
	if _, err := (&Flags{Bucket: "s3://bkt", TimeDivisor: 1}).Open(func(string) string { return "" }); err == nil {
		t.Error("no credentials: no error")
	}
	cf := filepath.Join(t.TempDir(), "creds")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=k\nAWS_SECRET_ACCESS_KEY=s\n"), 0o644)
	if _, err := (&Flags{Bucket: "s3://bkt", Credentials: cf, TimeDivisor: 1}).Open(getenv); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("world-readable credentials file: %v", err)
	}
	// Rotation: a rewritten file is read again.
	os.Chmod(cf, 0o600)
	c, err = (&Flags{Bucket: "s3://bkt", Credentials: cf, TimeDivisor: 1}).Open(getenv)
	if err != nil {
		t.Fatal(err)
	}
	tmp := cf + ".new"
	os.WriteFile(tmp, []byte("AWS_ACCESS_KEY_ID=k2\nAWS_SECRET_ACCESS_KEY=s2\n"), 0o600)
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(tmp, later, later)
	os.Rename(tmp, cf)
	if cr, _ := c.Credentials(); cr.AccessKeyID != "k2" {
		t.Fatalf("after rotation: %q", cr.AccessKeyID)
	}
}
