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

	mu   sync.Mutex
	objs map[string]string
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
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, b)
	case r.Method == "DELETE":
		f.mu.Lock()
		delete(f.objs, key)
		f.mu.Unlock()
		w.WriteHeader(204)
	case r.Method == "PUT":
		body, _ := io.ReadAll(r.Body)
		inm, im := r.Header.Get("If-None-Match"), r.Header.Get("If-Match")
		ok := func() bool {
			cur, exists := f.objs[key]
			switch {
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
			f.objs[key] = string(body)
			f.mu.Unlock()
		} else {
			f.mu.Lock()
			if !ok() {
				f.mu.Unlock()
				w.WriteHeader(412)
				return
			}
			f.objs[key] = string(body)
			f.mu.Unlock()
		}
		w.Header().Set("ETag", f.etag(string(body)))
	default:
		w.WriteHeader(405)
	}
}

func checkAgainst(t *testing.T, f *checkFake) (*checkFake, error) {
	t.Helper()
	f.objs = map[string]string{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	c := &Config{Bucket: "bkt", Prefix: "tw/", Region: "us-east-1", Endpoint: u,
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
