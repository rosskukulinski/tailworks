//go:build e2edocluster

package docluster

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHostdGCS: a replicated workload on a gs:// bucket. workerd's cluster
// client speaks S3 to hostd's proxy, and the proxy speaks Cloud Storage's
// XML API: generation preconditions instead of If-Match and If-None-Match,
// generations as versions (hostd/dobucket/gcs.go). The bucket is fakeGCS,
// which behaves as Cloud Storage does where it matters: it ignores If-Match
// and If-None-Match on a PUT, so a proxy that forwarded them untranslated
// would let every conditional write through, and workerd's own startup
// check (and hostd's) would refuse it.
//
// It covers startup (both checks), writes, and a redeploy, whose new
// workerd takes the object over from the bucket.
func TestHostdGCS(t *testing.T) {
	g := startFakeGCS(t)
	rf := &rustfs{addr: g.addr, key: "GOOG1EXAMPLE", secret: "secret"}
	e := newTwEnv(t, rf, "gcs-bucket")
	e.scheme = "gs"
	e.startHost("h1", false)
	bundle := e.kvBundle()
	d, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("deploy: %d %s", st, b)
	}
	d = e.waitActive(d.DeploymentID, 90*time.Second)
	host := d.Endpoint.MagicDNS
	for i := 0; i < 3; i++ {
		k := fmt.Sprintf("a%d", i)
		waitFor(t, e, 30*time.Second, "put "+k, func() bool { return e.kvPut(host, "o", k, "1") == nil })
	}
	d2, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("redeploy: %d %s", st, b)
	}
	d2 = e.waitActive(d2.DeploymentID, 90*time.Second)
	kv, w := e.eventuallyDump(d2.Endpoint.MagicDNS, "o", 60*time.Second)
	if len(kv) != 3 {
		t.Fatalf("after the redeploy: %v", kv)
	}
	if s, detail, _ := e.kvState("h1"); s != "replicated" || !strings.Contains(detail, "gs://gcs-bucket/") {
		t.Fatalf("state %q %q, want replicated on gs://gcs-bucket/", s, detail)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	t.Logf("redeploy: the object answered %s later; Cloud Storage saw %d creates (generation 0), %d replaces (a generation), %d refused, %d objects",
		w.Round(time.Millisecond), g.creates, g.replaces, g.refused, len(g.objs))
	if g.s3Conds > 0 {
		t.Fatalf("%d requests reached Cloud Storage with If-Match or If-None-Match, which it ignores", g.s3Conds)
	}
	if g.unsigned > 0 {
		t.Fatalf("%d requests carried x-goog-* headers outside the signature", g.unsigned)
	}
	if g.creates == 0 || g.replaces == 0 {
		t.Fatalf("no generation preconditions reached the bucket: %d creates, %d replaces", g.creates, g.replaces)
	}
}

// fakeGCS is Cloud Storage's XML API, as much of it as workerd's cluster
// client uses: PUT, GET, HEAD and DELETE of objects, and ListObjectsV2.
// Every write gets a new generation; x-goog-if-generation-match is the
// only precondition it applies.
type fakeGCS struct {
	addr string

	mu      sync.Mutex
	objs    map[string]gcsObj
	lastGen int64

	creates, replaces, refused, s3Conds, unsigned int
}

type gcsObj struct {
	body []byte
	gen  int64
	meta http.Header
	at   time.Time
}

func startFakeGCS(t *testing.T) *fakeGCS {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGCS{addr: ln.Addr().String(), objs: map[string]gcsObj{}}
	srv := &http.Server{Handler: g}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return g
}

func (g *fakeGCS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "" {
		g.s3Conds++
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") {
		w.WriteHeader(403)
		io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
		return
	}
	for k := range r.Header {
		if lk := strings.ToLower(k); strings.HasPrefix(lk, "x-goog-") && !strings.Contains(auth, lk) {
			g.unsigned++
		}
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket == "" {
		w.WriteHeader(400)
		return
	}
	if key == "" {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		g.list(w, r)
		return
	}
	switch r.Method {
	case "PUT":
		body, _ := io.ReadAll(r.Body)
		cur, exists := g.objs[key]
		if c := r.Header.Get("X-Goog-If-Generation-Match"); c != "" {
			ok := (c == "0" && !exists) || (exists && c == strconv.FormatInt(cur.gen, 10))
			if c == "0" {
				g.creates++
			} else {
				g.replaces++
			}
			if !ok {
				g.refused++
				w.WriteHeader(412)
				io.WriteString(w, "<Error><Code>PreconditionFailed</Code></Error>")
				return
			}
		}
		g.lastGen++
		meta := http.Header{}
		for k, vs := range r.Header {
			if strings.HasPrefix(strings.ToLower(k), "x-goog-meta-") {
				meta[k] = vs
			}
		}
		g.objs[key] = gcsObj{body: body, gen: g.lastGen, meta: meta, at: time.Now()}
		w.Header().Set("ETag", etagOf(body))
		w.Header().Set("X-Goog-Generation", strconv.FormatInt(g.lastGen, 10))
	case "GET", "HEAD":
		o, ok := g.objs[key]
		if !ok {
			w.WriteHeader(404)
			io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}
		for k, vs := range o.meta {
			w.Header()[k] = vs
		}
		w.Header().Set("ETag", etagOf(o.body))
		w.Header().Set("X-Goog-Generation", strconv.FormatInt(o.gen, 10))
		w.Header().Set("Last-Modified", o.at.UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Length", strconv.Itoa(len(o.body)))
		if r.Method == "GET" {
			w.Write(o.body)
		}
	case "DELETE":
		delete(g.objs, key)
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

func (g *fakeGCS) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	prefix, delim := q.Get("prefix"), q.Get("delimiter")
	maxKeys := 1000
	if n, err := strconv.Atoi(q.Get("max-keys")); err == nil && n > 0 && n < maxKeys {
		maxKeys = n
	}
	var keys []string
	for k := range g.objs {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	type content struct {
		Key          string
		Generation   int64
		LastModified string
		ETag         string
		Size         int
	}
	var out struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Prefix                string
		IsTruncated           bool
		NextContinuationToken string `xml:",omitempty"`
		Contents              []content
		CommonPrefixes        []struct{ Prefix string }
	}
	out.Prefix = prefix
	start := q.Get("continuation-token")
	seen := map[string]bool{}
	n := 0
	for _, k := range keys {
		if start != "" && k <= start {
			continue
		}
		if n == maxKeys {
			out.IsTruncated = true // NextContinuationToken: the last key listed
			break
		}
		if delim != "" {
			if i := strings.Index(k[len(prefix):], delim); i >= 0 {
				p := k[:len(prefix)+i+len(delim)]
				if !seen[p] {
					seen[p] = true
					out.CommonPrefixes = append(out.CommonPrefixes, struct{ Prefix string }{p})
				}
				continue
			}
		}
		o := g.objs[k]
		out.Contents = append(out.Contents, content{Key: k, Generation: o.gen, LastModified: o.at.UTC().Format(time.RFC3339Nano), ETag: etagOf(o.body), Size: len(o.body)})
		n++
		out.NextContinuationToken = k
	}
	if !out.IsTruncated {
		out.NextContinuationToken = ""
	}
	w.Header().Set("Content-Type", "application/xml")
	xml.NewEncoder(w).Encode(out)
}

// etagOf is Cloud Storage's ETag of a simple upload: the MD5 of the bytes,
// which repeats for identical bytes (why it can't be a version).
func etagOf(b []byte) string {
	s := md5.Sum(b)
	return `"` + hex.EncodeToString(s[:]) + `"`
}
