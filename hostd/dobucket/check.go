package dobucket

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/r2"
)

// Check tells whether the bucket does what workerd's cluster mode needs
// (ADR-056, docs/do-replication.md#which-buckets-work), before workloads
// depend on it.
//
// workerd checks conditional writes itself when it opens the bucket, but
// one write at a time (server/cluster/cluster.rs
// check_conditional_writes). Taking over an object rests on exactly one of
// several racing conditional writes winning, and some S3-compatible
// servers let two win, or ignore the conditions altogether (Garage, Cloud
// Storage's S3 API). Check races them too:
//
//   - If-None-Match: * creates an absent key once, and refuses the second
//     create (412);
//   - If-Match: <ETag> replaces that version once, and refuses a stale
//     ETag; ETags are strong;
//   - of racing creates, and of racing replaces of one version, at most one
//     succeeds, and the object then holds the winner's body;
//   - ListObjectsV2 under a prefix, GET and DELETE work.
//
// It writes only under <prefix>_tw-bucket-check/<random>/ and deletes what
// it wrote. Tenant and workload names can't start with '_', so no
// workload's keys are under it.

// CheckKind says why the bucket failed the check.
type CheckKind string

const (
	// CheckUnsupported: the bucket answered, but doesn't do what cluster
	// mode needs. Replication can't use it.
	CheckUnsupported CheckKind = "unsupported"
	// CheckDenied: the bucket refused the credentials or the request
	// (401/403), or has no such bucket.
	CheckDenied CheckKind = "denied"
	// CheckUnreachable: no answer, a timeout or a server error. It may pass
	// later.
	CheckUnreachable CheckKind = "unreachable"
)

// CheckError is a failed check.
type CheckError struct {
	Kind CheckKind
	Msg  string
}

func (e *CheckError) Error() string { return e.Msg }

// checkRacers is how many writers race in each round.
const (
	checkRacers = 8
	checkRounds = 3
)

// CheckTimeout bounds a whole Check.
const CheckTimeout = 30 * time.Second

// Check runs the checks against the bucket. A nil error means the bucket
// passed; otherwise the error is a *CheckError.
func (c *Config) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	ck := &checker{cfg: c, client: &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConnsPerHost:   checkRacers * 2,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}}}
	var rb [8]byte
	rand.Read(rb[:])
	ck.base = c.Prefix + "_tw-bucket-check/" + hex.EncodeToString(rb[:]) + "/"
	defer ck.cleanup()
	return ck.run(ctx)
}

type checker struct {
	cfg    *Config
	client *http.Client
	base   string

	mu      sync.Mutex
	written map[string]bool
}

func (ck *checker) run(ctx context.Context) error {
	// A create, then a second create of the same key.
	st, e1, err := ck.put(ctx, "own", "a", "If-None-Match", "*")
	if err != nil {
		return err
	}
	if st != 200 {
		return unsupported("refused a create of an absent key with If-None-Match: * (status %d)", st)
	}
	if e1 == "" || strings.HasPrefix(e1, "W/") {
		return unsupported("answered a PUT with ETag %q: cluster mode needs a strong ETag for If-Match", e1)
	}
	st, _, err = ck.put(ctx, "own", "b", "If-None-Match", "*")
	if err != nil {
		return err
	}
	if st < 300 {
		return unsupported("ignores If-None-Match: a second create of the same key succeeded (status %d, want 412)", st)
	}
	if body, err := ck.get(ctx, "own"); err != nil {
		return err
	} else if body != "a" {
		return unsupported("a refused create changed the object (it holds %q, want %q)", body, "a")
	}

	// Replacing that version, then replacing it again with the stale ETag.
	st, e2, err := ck.put(ctx, "own", "c", "If-Match", e1)
	if err != nil {
		return err
	}
	if st != 200 || e2 == "" || e2 == e1 {
		return unsupported("refused, or answered no new ETag for, an If-Match replace of the current version (status %d, ETag %q)", st, e2)
	}
	st, _, err = ck.put(ctx, "own", "d", "If-Match", e1)
	if err != nil {
		return err
	}
	if st < 300 {
		return unsupported("ignores If-Match: a replace with a stale ETag succeeded (status %d, want 412)", st)
	}

	// Races.
	for round := 0; round < checkRounds; round++ {
		key := fmt.Sprintf("race-create/%d", round)
		if err := ck.race(ctx, key, "If-None-Match", func(int) string { return "*" }); err != nil {
			return err
		}
	}
	for round := 0; round < checkRounds; round++ {
		key := fmt.Sprintf("race-replace/%d", round)
		st, etag, err := ck.put(ctx, key, "0", "", "")
		if err != nil {
			return err
		}
		if st != 200 {
			return unsupported("refused a plain PUT (status %d)", st)
		}
		if err := ck.race(ctx, key, "If-Match", func(int) string { return etag }); err != nil {
			return err
		}
	}

	// A listing finds what was written.
	keys, err := ck.list(ctx)
	if err != nil {
		return err
	}
	if !keys[ck.base+"own"] {
		return unsupported("ListObjectsV2 under %s didn't list a key just written", ck.base)
	}
	return nil
}

// race sends checkRacers conditional PUTs of key at once. At most one may
// succeed, and the object must then hold its body.
func (ck *checker) race(ctx context.Context, key, cond string, val func(int) string) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	winner := ""
	var firstErr error
	for i := 0; i < checkRacers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf("racer-%d", i)
			st, _, err := ck.put(ctx, key, body, cond, val(i))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			codes[st]++
			if st < 300 {
				winner = body
			}
		}(i)
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	wins := 0
	for st, n := range codes {
		if st < 300 {
			wins += n
		}
	}
	if wins > 1 {
		return unsupported("%d of %d racing %s PUTs of one key all succeeded (status counts %v): two hosts could both take over one Durable Object", wins, checkRacers, cond, codes)
	}
	if wins == 1 {
		if body, err := ck.get(ctx, key); err != nil {
			return err
		} else if body != winner {
			return unsupported("after racing %s PUTs the object holds %q, not the one write that succeeded (%q)", cond, body, winner)
		}
	}
	return nil
}

func unsupported(format string, args ...any) error {
	return &CheckError{Kind: CheckUnsupported, Msg: "the bucket " + fmt.Sprintf(format, args...)}
}

// do sends one signed request for key (under ck.base), or for a listing
// when key is "" and q is set. Transport errors, 5xx and 429 are
// CheckUnreachable; 401, 403 and NoSuchBucket are CheckDenied; 501 is
// CheckUnsupported. Other statuses are the caller's.
func (ck *checker) do(ctx context.Context, method, key string, q url.Values, body []byte, hdr http.Header) (int, http.Header, []byte, error) {
	creds, err := ck.cfg.Credentials()
	if err != nil {
		return 0, nil, nil, &CheckError{Kind: CheckDenied, Msg: err.Error()}
	}
	u := *ck.cfg.Endpoint
	u.Path = "/" + ck.cfg.Bucket
	if key != "" {
		u.Path += "/" + ck.base + key
	}
	u.RawPath = ""
	u.RawQuery = q.Encode()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return 0, nil, nil, err
	}
	for k, vs := range hdr {
		req.Header[k] = vs
	}
	if body != nil {
		req.ContentLength = int64(len(body))
	}
	if err := ck.cfg.toBackend(req.Header, method); err != nil { // gcs.go: as the proxy sends it
		return http.StatusPreconditionFailed, http.Header{}, nil, nil
	}
	r2.SignV4(req, creds, ck.cfg.Region, r2.UnsignedPayload, time.Now())
	resp, err := ck.client.Do(req)
	if err != nil {
		return 0, nil, nil, &CheckError{Kind: CheckUnreachable, Msg: "the bucket at " + ck.cfg.Endpoint.Redacted() + " didn't answer: " + err.Error()}
	}
	defer resp.Body.Close()
	ck.cfg.fromBackend(resp.Header) // gcs.go
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch code := s3Code(rb); {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return 0, nil, nil, &CheckError{Kind: CheckDenied, Msg: fmt.Sprintf("the bucket refused %s %s (%d %s): check the credentials, and that they may read, write, list and delete under %s", method, ck.what(key), resp.StatusCode, code, ck.cfg.Prefix+"*")}
	case code == "NoSuchBucket":
		return 0, nil, nil, &CheckError{Kind: CheckDenied, Msg: "no bucket " + ck.cfg.Bucket + " at " + ck.cfg.Endpoint.Redacted()}
	case resp.StatusCode == 501:
		return 0, nil, nil, unsupported("doesn't implement %s %s with these headers (501 %s)", method, ck.what(key), code)
	case resp.StatusCode == 429 || resp.StatusCode >= 500:
		return 0, nil, nil, &CheckError{Kind: CheckUnreachable, Msg: fmt.Sprintf("the bucket answered %s %s with %d %s", method, ck.what(key), resp.StatusCode, code)}
	}
	return resp.StatusCode, resp.Header, rb, nil
}

func (ck *checker) what(key string) string {
	if key == "" {
		return "a listing of " + ck.base
	}
	return ck.base + key
}

// put is a PUT of body to key, with one condition header (cond "" for
// none). It returns the status and the ETag. 409 (AWS S3's answer to a
// conditional write that raced another) counts as refused, like 412.
func (ck *checker) put(ctx context.Context, key, body, cond, val string) (int, string, error) {
	h := http.Header{}
	if cond != "" {
		h.Set(cond, val)
	}
	ck.mu.Lock()
	if ck.written == nil {
		ck.written = map[string]bool{}
	}
	ck.written[key] = true
	ck.mu.Unlock()
	st, rh, _, err := ck.do(ctx, "PUT", key, nil, []byte(body), h)
	if err != nil {
		return 0, "", err
	}
	if st >= 300 && st != 412 && st != 409 {
		return 0, "", unsupported("answered a %sPUT with status %d (want 200, or 412 when the condition fails)", condLabel(cond), st)
	}
	return st, rh.Get("ETag"), nil
}

func condLabel(cond string) string {
	if cond == "" {
		return ""
	}
	return cond + " "
}

func (ck *checker) get(ctx context.Context, key string) (string, error) {
	st, _, b, err := ck.do(ctx, "GET", key, nil, nil, nil)
	if err != nil {
		return "", err
	}
	if st != 200 {
		return "", unsupported("answered a GET of a key just written with status %d", st)
	}
	return string(b), nil
}

func (ck *checker) list(ctx context.Context) (map[string]bool, error) {
	q := url.Values{"list-type": {"2"}, "prefix": {ck.base}}
	st, _, b, err := ck.do(ctx, "GET", "", q, nil, nil)
	if err != nil {
		return nil, err
	}
	if st != 200 {
		return nil, unsupported("answered ListObjectsV2 with status %d", st)
	}
	var out struct {
		Contents []struct{ Key string }
	}
	if err := xml.Unmarshal(b, &out); err != nil {
		return nil, unsupported("answered ListObjectsV2 with XML that doesn't parse: %v", err)
	}
	keys := map[string]bool{}
	for _, c := range out.Contents {
		keys[c.Key] = true
	}
	return keys, nil
}

// cleanup deletes every key the check wrote, best effort.
func (ck *checker) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ck.mu.Lock()
	keys := make([]string, 0, len(ck.written))
	for k := range ck.written {
		keys = append(keys, k)
	}
	ck.mu.Unlock()
	for _, k := range keys {
		ck.do(ctx, "DELETE", k, nil, nil, nil)
	}
}

// s3Code is the <Code> of an S3 error body, or "".
func s3Code(b []byte) string {
	var e struct{ Code string }
	if xml.Unmarshal(b, &e) != nil {
		return ""
	}
	return e.Code
}

// IsCheckKind tells whether err is a *CheckError of kind k.
func IsCheckKind(err error, k CheckKind) bool {
	var ce *CheckError
	return errors.As(err, &ce) && ce.Kind == k
}
