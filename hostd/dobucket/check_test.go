package dobucket

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// checkFake is an S3 bucket that does conditional writes right, or wrong
// in one of the ways real servers have.
type checkFake struct {
	ignoreConds bool // Garage, Cloud Storage's S3 API: accepts and ignores them
	racy        bool // checks the condition, then writes without holding a lock
	weakETag    bool
	status      int // answer every request with this, when set
	// gcs is Cloud Storage's XML API: If-Match and If-None-Match on a PUT
	// are ignored, x-goog-if-generation-match is the precondition, and each
	// write gets a new x-goog-generation (its ETag is the MD5 of the bytes).
	gcs bool

	mu       sync.Mutex
	objs     map[string]string
	gens     map[string]int64
	lastGen  int64
	unsigned []string // x-goog-* headers sent but not signed
}

func (f *checkFake) etag(body string) string {
	s := md5.Sum([]byte(body))
	e := `"` + hex.EncodeToString(s[:]) + `"`
	if f.weakETag {
		return "W/" + e
	}
	return e
}

func (f *checkFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.status != 0 {
		w.WriteHeader(f.status)
		io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/bkt")
	key := strings.TrimPrefix(path, "/")
	switch {
	case r.Method == "GET" && key == "":
		f.mu.Lock()
		var keys []string
		for k := range f.objs {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				keys = append(keys, k)
			}
		}
		f.mu.Unlock()
		sort.Strings(keys)
		var out struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []struct{ Key string }
		}
		for _, k := range keys {
			out.Contents = append(out.Contents, struct{ Key string }{k})
		}
		xml.NewEncoder(w).Encode(out)
	case r.Method == "GET":
		f.mu.Lock()
		b, ok := f.objs[key]
		gen := f.gens[key]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		if f.gcs {
			w.Header().Set("x-goog-generation", strconv.FormatInt(gen, 10))
		}
		w.Header().Set("ETag", f.etag(b))
		io.WriteString(w, b)
	case r.Method == "DELETE":
		f.mu.Lock()
		delete(f.objs, key)
		f.mu.Unlock()
		w.WriteHeader(204)
	case r.Method == "PUT":
		body, _ := io.ReadAll(r.Body)
		inm, im := r.Header.Get("If-None-Match"), r.Header.Get("If-Match")
		f.mu.Lock()
		for k := range r.Header {
			if lk := strings.ToLower(k); strings.HasPrefix(lk, "x-goog-") && !strings.Contains(r.Header.Get("Authorization"), lk) {
				f.unsigned = append(f.unsigned, lk)
			}
		}
		f.mu.Unlock()
		ok := func() bool {
			cur, exists := f.objs[key]
			switch {
			case f.gcs:
				g := r.Header.Get("x-goog-if-generation-match")
				switch {
				case g == "":
					return true
				case g == "0":
					return !exists
				}
				return exists && strconv.FormatInt(f.gens[key], 10) == g
			case f.ignoreConds:
				return true
			case inm == "*":
				return !exists
			case im != "":
				return exists && f.etag(cur) == im
			}
			return true
		}
		if f.racy {
			f.mu.Lock()
			pass := ok()
			f.mu.Unlock()
			time.Sleep(20 * time.Millisecond) // the window two writers both pass in
			if !pass {
				w.WriteHeader(412)
				return
			}
			f.mu.Lock()
			f.write(key, string(body))
			f.mu.Unlock()
		} else {
			f.mu.Lock()
			if !ok() {
				f.mu.Unlock()
				w.WriteHeader(412)
				return
			}
			gen := f.write(key, string(body))
			f.mu.Unlock()
			if f.gcs {
				w.Header().Set("x-goog-generation", strconv.FormatInt(gen, 10))
			}
		}
		w.Header().Set("ETag", f.etag(string(body)))
	default:
		w.WriteHeader(405)
	}
}

// write stores body under key with a new generation (f.mu held).
func (f *checkFake) write(key, body string) int64 {
	f.lastGen++
	f.objs[key], f.gens[key] = body, f.lastGen
	return f.lastGen
}

func checkAgainst(t *testing.T, f *checkFake) (*checkFake, error) {
	return checkAgainstAs(t, f, false)
}

// checkAgainstAs runs the check with the bucket given as gs:// (gcs) or
// s3://.
func checkAgainstAs(t *testing.T, f *checkFake, gcs bool) (*checkFake, error) {
	t.Helper()
	f.objs, f.gens = map[string]string{}, map[string]int64{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	c := &Config{Bucket: "bkt", Prefix: "tw/", Region: "us-east-1", Endpoint: u, GCS: gcs,
		getenv: func(k string) string {
			return map[string]string{"AWS_ACCESS_KEY_ID": "AK", "AWS_SECRET_ACCESS_KEY": "SK"}[k]
		}}
	return f, c.Check(context.Background())
}

func TestCheckPassesAConformingBucket(t *testing.T) {
	f, err := checkAgainst(t, &checkFake{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(f.objs) != 0 {
		t.Fatalf("Check left keys behind: %v", f.objs)
	}
}

func TestCheckRefuses(t *testing.T) {
	for _, tc := range []struct {
		name string
		fake *checkFake
		kind CheckKind
		want string
	}{
		{"ignores conditions", &checkFake{ignoreConds: true}, CheckUnsupported, "ignores If-None-Match"},
		{"racing writers both win", &checkFake{racy: true}, CheckUnsupported, "racing If-None-Match PUTs"},
		{"weak ETags", &checkFake{weakETag: true}, CheckUnsupported, "strong ETag"},
		{"denied", &checkFake{status: 403}, CheckDenied, "refused"},
		{"server errors", &checkFake{status: 503}, CheckUnreachable, "503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := checkAgainst(t, tc.fake)
			if !IsCheckKind(err, tc.kind) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Check = %v, want a %s error containing %q", err, tc.kind, tc.want)
			}
			if tc.fake.status == 0 && len(f.objs) != 0 {
				t.Fatalf("Check left keys behind: %v", f.objs)
			}
		})
	}
}

func TestCheckUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(srv.URL)
	srv.Close()
	c := &Config{Bucket: "bkt", Region: "us-east-1", Endpoint: u,
		getenv: func(k string) string { return "x" }}
	if err := c.Check(context.Background()); !IsCheckKind(err, CheckUnreachable) {
		t.Fatalf("Check against a closed port = %v, want unreachable", err)
	}
}

// A Cloud Storage bucket passes as gs:// (the check, like the proxy,
// sends generation preconditions, signed) and fails as s3://, where its
// XML API ignores If-None-Match and If-Match on a PUT.
func TestCheckGCS(t *testing.T) {
	f, err := checkAgainstAs(t, &checkFake{gcs: true}, true)
	if err != nil {
		t.Fatalf("gs:// against Cloud Storage: %v", err)
	}
	if len(f.unsigned) > 0 {
		t.Fatalf("x-goog-* headers sent unsigned: %v", f.unsigned)
	}
	if len(f.objs) != 0 {
		t.Fatalf("Check left keys behind: %v", f.objs)
	}
	_, err = checkAgainstAs(t, &checkFake{gcs: true}, false)
	if !IsCheckKind(err, CheckUnsupported) || !strings.Contains(err.Error(), "ignores If-None-Match") {
		t.Fatalf("s3:// against Cloud Storage = %v, want unsupported: ignores If-None-Match", err)
	}
}
