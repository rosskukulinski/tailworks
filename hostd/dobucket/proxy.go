package dobucket

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/r2"
	"github.com/rosskukulinski/tailworks/internal/shutconn"
)

// Proxy is one workload instance's way to the bucket: an S3 endpoint on
// loopback that its workerd's cluster mode uses (aws_endpoint), so that
//
//   - the bucket's credentials stay in hostd. workerd signs with
//     credentials minted for this proxy alone; the proxy checks that
//     signature, then signs the request again with the bucket's own;
//   - the workload reaches only its own keys (<scope>/…): any other key,
//     bucket or listing prefix is refused with 403, so one tenant's
//     workerd can't read another's objects even with the same bucket;
//   - its sandbox needs one loopback port, not the bucket's address;
//   - hostd can cut it off: Close refuses new requests and cancels the
//     ones in flight (a fenced or stopped instance's late uploads).
//
// It also keeps the bucket's health as the workload sees it (Health) and
// can probe the bucket on its own (Probe), for hostd's outage handling.
type Proxy struct {
	cfg   *Config
	scope string
	// creds are what workerd signs with (Options); never the bucket's.
	creds  r2.Credentials
	ln     net.Listener
	srv    *http.Server
	client *http.Client
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	lastOK  time.Time
	lastErr time.Time
	errText string
	refused int
}

// proxyRegion is the region workerd signs for (the proxy's own).
const proxyRegion = "us-east-1"

// Listen starts a proxy for the workload whose keys are under scope
// (Config.Scope), on 127.0.0.1 with an ephemeral port.
func Listen(cfg *Config, scope string) (*Proxy, error) {
	if scope == "" || strings.HasSuffix(scope, "/") {
		return nil, fmt.Errorf("dobucket: bad scope %q", scope)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var kb, sb [24]byte
	rand.Read(kb[:])
	rand.Read(sb[:])
	ctx, cancel := context.WithCancel(context.Background())
	p := &Proxy{cfg: cfg, scope: scope, ln: ln, ctx: ctx, cancel: cancel,
		creds: r2.Credentials{AccessKeyID: "TWDO" + strings.ToUpper(hex.EncodeToString(kb[:8])), SecretAccessKey: hex.EncodeToString(sb[:])},
		client: &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 2 * time.Minute, // workerd bounds its own requests (20 s and up)
		}}}
	p.srv = &http.Server{Handler: p, ReadHeaderTimeout: 30 * time.Second}
	go p.srv.Serve(shutconn.Listener(ln)) // #784
	return p, nil
}

// Endpoint is the proxy's URL (workerd's aws_endpoint).
func (p *Proxy) Endpoint() string { return "http://" + p.ln.Addr().String() }

// Port is the proxy's loopback port (the sandbox's one allowed connect).
func (p *Proxy) Port() uint16 { return uint16(p.ln.Addr().(*net.TCPAddr).Port) }

// Region is the region workerd signs for.
func (p *Proxy) Region() string { return proxyRegion }

// Credentials are the proxy's own credentials, for workerd's config. They
// open nothing but this proxy.
func (p *Proxy) Credentials() r2.Credentials { return p.creds }

// Scope is the workload's key prefix (without the trailing slash).
func (p *Proxy) Scope() string { return p.scope }

// Bucket is workerd's cluster bucket URL: s3://<bucket>/<scope>. It is
// s3:// for a gs:// bucket too: workerd speaks S3 to the proxy (gcs.go).
func (p *Proxy) Bucket() string { return "s3://" + p.cfg.Bucket + "/" + p.scope }

// Close stops the proxy: no new requests, and the ones in flight are
// cancelled.
func (p *Proxy) Close() {
	p.cancel()
	p.srv.Close()
}

// Health is what the proxy saw of the bucket: its last answer, its last
// failure (no answer, or a 5xx) and that failure's text.
func (p *Proxy) Health() (lastOK, lastErr time.Time, errText string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastOK, p.lastErr, p.errText
}

// Refused counts the requests the proxy refused (bad signature, or a key
// outside the workload's scope).
func (p *Proxy) Refused() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused
}

func (p *Proxy) note(status int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // not the proxy-internal URL
	}
	switch {
	case err != nil:
		p.lastErr, p.errText = time.Now(), err.Error()
	case status >= 500:
		p.lastErr, p.errText = time.Now(), fmt.Sprintf("the bucket answered %d", status)
	default:
		p.lastOK = time.Now()
	}
}

func (p *Proxy) refuse(w http.ResponseWriter, why string) {
	p.mu.Lock()
	p.refused++
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Error><Code>AccessDenied</Code><Message>%s</Message></Error>", xmlEscape(why))
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// What the proxy forwards is an allowlist of what workerd's cluster client
// sends for Durable Object storage (server/cluster/client.rs and s3.rs at
// the pinned tag): GET, HEAD, PUT and DELETE of keys with no query string,
// and ListObjectsV2 on the bucket. Everything else is refused, not
// stripped, so a change in workerd's client fails loudly in
// `make e2e-do-cluster`. In particular nothing may make the bucket act on
// a key outside the scope on the workload's behalf (x-amz-copy-source*,
// UploadPartCopy) or widen access (ACLs, grants, policies): the proxy signs
// with the bucket's own credentials, which reach every tenant's prefix.
// Multipart uploads are refused too: only workerd's `bucket` service uses
// them, and tailworks never configures one.

// keyMethods are the methods allowed on a key.
var keyMethods = map[string]bool{
	http.MethodGet:    true,
	http.MethodHead:   true,
	http.MethodPut:    true,
	http.MethodDelete: true,
}

// listParams are the ListObjectsV2 query parameters allowed on the bucket.
var listParams = map[string]bool{
	"continuation-token": true,
	"delimiter":          true,
	"encoding-type":      true,
	"fetch-owner":        true,
	"list-type":          true,
	"max-keys":           true,
	"prefix":             true,
	"start-after":        true,
}

// forwardHeaders are the request headers forwarded to the bucket (besides
// x-amz-meta-*, an object's own metadata). Others are dropped; the signing
// headers are replaced.
var forwardHeaders = map[string]bool{
	"Cache-Control":       true,
	"Content-Disposition": true,
	"Content-Encoding":    true,
	"Content-Language":    true,
	"Content-Length":      true,
	"Content-Md5":         true,
	"Content-Type":        true,
	"If-Match":            true,
	"If-Modified-Since":   true,
	"If-None-Match":       true,
	"If-Unmodified-Since": true,
	"Range":               true,
}

// signingHeaders are the x-amz-* headers of workerd's own signature,
// replaced by the proxy's.
var signingHeaders = map[string]bool{
	"X-Amz-Content-Sha256": true,
	"X-Amz-Date":           true,
	"X-Amz-Security-Token": true,
}

// check decides whether the request is one workerd's cluster client makes,
// inside the workload's scope.
func (p *Proxy) check(r *http.Request) error {
	if err := r2.VerifyV4(r, p.creds, proxyRegion); err != nil {
		return err
	}
	for k := range r.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-") && !signingHeaders[http.CanonicalHeaderKey(k)] && !strings.HasPrefix(lk, "x-amz-meta-") {
			return fmt.Errorf("header %s is not allowed", lk)
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, _ := strings.Cut(path, "/")
	if bucket != p.cfg.Bucket {
		return fmt.Errorf("bucket %q is not this workload's", bucket)
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return fmt.Errorf("bad query: %v", err)
	}
	if key == "" { // bucket level: ListObjectsV2 of the workload's own keys
		if r.Method != http.MethodGet {
			return fmt.Errorf("%s on the bucket", r.Method)
		}
		for k, vs := range q {
			if !listParams[k] || len(vs) != 1 {
				return fmt.Errorf("query parameter %q is not allowed on the bucket", k)
			}
		}
		if q.Get("list-type") != "2" {
			return errors.New("only ListObjectsV2 (list-type=2) is allowed on the bucket")
		}
		if !strings.HasPrefix(q.Get("prefix"), p.scope+"/") {
			return fmt.Errorf("listing %q, outside %s/", q.Get("prefix"), p.scope)
		}
		return nil
	}
	if !keyMethods[r.Method] {
		return fmt.Errorf("%s on a key", r.Method)
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return fmt.Errorf("query %q on a key is not allowed", r.URL.RawQuery)
	}
	if !strings.HasPrefix(key, p.scope+"/") || key == p.scope+"/.." || strings.Contains(key, "/../") || strings.HasSuffix(key, "/..") ||
		strings.ContainsAny(key, "\\\x00") {
		return fmt.Errorf("key %q is outside %s/", key, p.scope)
	}
	return nil
}

// forwarded reports whether request header k goes to the bucket.
func forwarded(k string) bool {
	return forwardHeaders[http.CanonicalHeaderKey(k)] || strings.HasPrefix(strings.ToLower(k), "x-amz-meta-")
}

// dropHeaders are response headers not passed back (hop-by-hop).
var dropHeaders = map[string]bool{
	"Connection":        true,
	"Keep-Alive":        true,
	"Proxy-Connection":  true,
	"Te":                true,
	"Trailer":           true,
	"Transfer-Encoding": true,
	"Upgrade":           true,
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := p.check(r); err != nil {
		p.refuse(w, err.Error())
		return
	}
	creds, err := p.cfg.Credentials()
	if err != nil {
		p.note(0, err)
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	u := *p.cfg.Endpoint
	u.Path = r.URL.Path
	u.RawPath = r2.EscapePath(r.URL.Path)
	u.RawQuery = r.URL.RawQuery
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	var body io.Reader
	if r.ContentLength != 0 {
		body = r.Body
	}
	out, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		p.refuse(w, err.Error())
		return
	}
	for k, vs := range r.Header {
		if forwarded(k) {
			out.Header[k] = vs
		}
	}
	out.ContentLength = r.ContentLength
	if r.ContentLength == 0 {
		out.Body = http.NoBody
	}
	if err := p.cfg.toBackend(out.Header, r.Method); err != nil { // gcs.go
		p.note(http.StatusPreconditionFailed, nil)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusPreconditionFailed)
		io.WriteString(w, "<Error><Code>PreconditionFailed</Code><Message>"+xmlEscape(err.Error())+"</Message></Error>")
		return
	}
	r2.SignV4(out, creds, p.cfg.Region, r2.UnsignedPayload, time.Now())
	resp, err := p.client.Do(out)
	if err != nil {
		switch {
		case p.ctx.Err() != nil:
			err = errors.New("the instance's bucket access was cut off (stopped or fenced)")
		case r.Context().Err() != nil:
			err = fmt.Errorf("no answer from %s before workerd gave up on a %s", p.cfg.Endpoint.Host, r.Method)
		}
		p.note(0, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	p.note(resp.StatusCode, nil)
	p.cfg.fromBackend(resp.Header) // gcs.go
	for k, vs := range resp.Header {
		if !dropHeaders[http.CanonicalHeaderKey(k)] {
			w.Header()[k] = vs
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// Probe asks the bucket for one key of the workload's scope (a listing),
// as the proxy would forward it: nil once the bucket answers.
func (p *Proxy) Probe(ctx context.Context) error {
	creds, err := p.cfg.Credentials()
	if err != nil {
		return err
	}
	u := *p.cfg.Endpoint
	u.Path = "/" + p.cfg.Bucket
	u.RawPath = ""
	u.RawQuery = url.Values{"list-type": {"2"}, "max-keys": {"1"}, "prefix": {p.scope + "/"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return err
	}
	r2.SignV4(req, creds, p.cfg.Region, emptySHA256, time.Now())
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != 200 {
		return fmt.Errorf("the bucket answered %d to a listing of %s/", resp.StatusCode, p.scope)
	}
	return nil
}

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
