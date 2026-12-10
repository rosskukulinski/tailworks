package dobucket

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestGCSHeaderTranslation(t *testing.T) {
	c := &Config{GCS: true}
	h := http.Header{}
	h.Set("If-None-Match", "*")
	h.Set("X-Amz-Meta-Epoch", "7")
	if err := c.toBackend(h, "PUT"); err != nil {
		t.Fatal(err)
	}
	if h.Get("X-Goog-If-Generation-Match") != "0" || h.Get("If-None-Match") != "" || h.Get("X-Goog-Meta-Epoch") != "7" || h.Get("X-Amz-Meta-Epoch") != "" || h.Get("Accept-Encoding") != "" {
		t.Fatalf("create: %v", h)
	}
	h = http.Header{}
	h.Set("If-Match", `"1733"`)
	if err := c.toBackend(h, "PUT"); err != nil || h.Get("X-Goog-If-Generation-Match") != "1733" || h.Get("If-Match") != "" {
		t.Fatalf("replace: %v %v", err, h)
	}
	for _, bad := range []string{`"d41d8cd98f00b204e9800998ecf8427e"`, `"0"`, `""`} {
		h = http.Header{}
		h.Set("If-Match", bad)
		if err := c.toBackend(h, "PUT"); err != errNoGeneration {
			t.Fatalf("If-Match %s: %v, want errNoGeneration", bad, err)
		}
	}
	h = http.Header{}
	if c.toBackend(h, "GET"); h.Get("Accept-Encoding") != "gzip" {
		t.Fatalf("GET: %v", h)
	}
	r := http.Header{}
	r.Set("ETag", `"d41d8cd98f00b204e9800998ecf8427e"`)
	r.Set("X-Goog-Generation", "1733")
	r.Set("X-Goog-Meta-Epoch", "7")
	c.fromBackend(r)
	if r.Get("ETag") != `"1733"` || r.Get("X-Amz-Meta-Epoch") != "7" || r.Get("X-Goog-Meta-Epoch") != "" {
		t.Fatalf("response: %v", r)
	}
	// s3:// buckets are left alone.
	s3 := &Config{}
	h = http.Header{}
	h.Set("If-Match", `"abc"`)
	if err := s3.toBackend(h, "PUT"); err != nil || h.Get("If-Match") != `"abc"` {
		t.Fatalf("s3: %v %v", err, h)
	}
}

// The proxy, given a gs:// bucket, turns workerd's S3 conditional writes
// into Cloud Storage's generation preconditions and answers generations as
// ETags.
func TestProxyGCS(t *testing.T) {
	f := &checkFake{gcs: true, objs: map[string]string{}, gens: map[string]int64{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c := &Config{Bucket: "bkt", Prefix: "tw/", Region: "auto", Endpoint: u, GCS: true,
		getenv: func(k string) string {
			return map[string]string{"AWS_ACCESS_KEY_ID": "GOOG1", "AWS_SECRET_ACCESS_KEY": "s"}[k]
		}}
	p, err := Listen(c, "tw/tn_1/app")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Bucket() != "s3://bkt/tw/tn_1/app" {
		t.Fatalf("workerd's bucket = %q, want s3:// (it speaks S3 to the proxy)", p.Bucket())
	}
	key := "/bkt/tw/tn_1/app/v1/do/own.json"
	put := func(body string, h http.Header) *http.Response {
		return callH(t, p, p.Credentials(), "PUT", key, nil, body, h)
	}
	r := put("a", http.Header{"If-None-Match": {"*"}})
	e1 := r.Header.Get("ETag")
	if r.StatusCode != 200 || generation(e1) == "" {
		t.Fatalf("create: %d ETag %q, want 200 and a generation", r.StatusCode, e1)
	}
	if r := put("b", http.Header{"If-None-Match": {"*"}}); r.StatusCode != 412 {
		t.Fatalf("second create: %d, want 412", r.StatusCode)
	}
	// Identical bytes get a new version: the generation, not the MD5.
	r = put("a", http.Header{"If-Match": {e1}})
	e2 := r.Header.Get("ETag")
	if r.StatusCode != 200 || e2 == e1 || generation(e2) == "" {
		t.Fatalf("replace with the same bytes: %d ETag %q (was %q)", r.StatusCode, e2, e1)
	}
	if r := put("c", http.Header{"If-Match": {e1}}); r.StatusCode != 412 {
		t.Fatalf("stale replace: %d, want 412", r.StatusCode)
	}
	before := len(f.objs)
	if r := put("d", http.Header{"If-Match": {`"d41d8cd98f00b204e9800998ecf8427e"`}}); r.StatusCode != 412 {
		t.Fatalf("If-Match with an MD5: %d, want 412", r.StatusCode)
	}
	if g := callH(t, p, p.Credentials(), "GET", key, nil, "", nil); g.StatusCode != 200 || g.Header.Get("ETag") != e2 {
		t.Fatalf("GET: %d ETag %q, want %q", g.StatusCode, g.Header.Get("ETag"), e2)
	}
	if len(f.objs) != before || len(f.unsigned) > 0 {
		t.Fatalf("objects %d (was %d), unsigned x-goog headers %v", len(f.objs), before, f.unsigned)
	}
}
