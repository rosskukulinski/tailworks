//go:build e2edocluster

package docluster

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// s3c is a minimal S3 client for the test: SigV4 header auth, path-style
// URLs, the handful of calls the bucket checks and the layout inspection
// need. It is test code; hostd's own S3 client (hostd/r2) is not reused so
// this suite touches no production package.
type s3c struct {
	endpoint string // http://127.0.0.1:port
	bucket   string
	key, sec string
	hc       *http.Client
}

func (c *s3c) url(key string, q url.Values) string {
	u := c.endpoint + "/" + c.bucket
	if key != "" {
		u += "/" + key
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// do sends one signed request; hdr is added before signing.
func (c *s3c) do(method, key string, q url.Values, body []byte, hdr map[string]string) (*http.Response, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.url(key, q), rd)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	sum := sha256.Sum256(body)
	sign(req, c.key, c.sec, hex.EncodeToString(sum[:]), time.Now())
	hc := c.hc
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp, b, err
}

func (c *s3c) createBucket() error {
	resp, b, err := c.do("PUT", "", nil, nil, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 && !strings.Contains(string(b), "BucketAlreadyOwnedByYou") {
		return fmt.Errorf("create bucket: %s: %s", resp.Status, b)
	}
	return nil
}

type listResult struct {
	Contents []struct {
		Key  string
		Size int64
		ETag string
	}
	IsTruncated           bool
	NextContinuationToken string
	KeyCount              int
}

// list is ListObjectsV2 over prefix, following continuation tokens.
func (c *s3c) list(prefix string, maxKeys int) ([]string, int, error) {
	var keys []string
	pages := 0
	tok := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if maxKeys > 0 {
			q.Set("max-keys", fmt.Sprint(maxKeys))
		}
		if tok != "" {
			q.Set("continuation-token", tok)
		}
		resp, b, err := c.do("GET", "", q, nil, nil)
		if err != nil {
			return nil, pages, err
		}
		if resp.StatusCode != 200 {
			return nil, pages, fmt.Errorf("list: %s: %s", resp.Status, b)
		}
		pages++
		var lr listResult
		if err := xml.Unmarshal(b, &lr); err != nil {
			return nil, pages, fmt.Errorf("list: %v: %s", err, b)
		}
		for _, o := range lr.Contents {
			keys = append(keys, o.Key)
		}
		if !lr.IsTruncated {
			return keys, pages, nil
		}
		if lr.NextContinuationToken == "" {
			return nil, pages, fmt.Errorf("list: truncated without a continuation token")
		}
		tok = lr.NextContinuationToken
	}
}

// sign is AWS Signature V4 header auth for service s3, region us-east-1.
// Signed headers: host and every x-amz-* header.
func sign(req *http.Request, ak, sk, payload string, now time.Time) {
	const region = "us-east-1"
	amz := now.UTC().Format("20060102T150405Z")
	day := amz[:8]
	req.Header.Set("x-amz-date", amz)
	req.Header.Set("x-amz-content-sha256", payload)
	hdrs := map[string]string{"host": req.URL.Host}
	for k, vs := range req.Header {
		if lk := strings.ToLower(k); strings.HasPrefix(lk, "x-amz-") {
			hdrs[lk] = strings.Join(vs, ",")
		}
	}
	names := make([]string, 0, len(hdrs))
	for k := range hdrs {
		names = append(names, k)
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, k := range names {
		ch.WriteString(k + ":" + strings.TrimSpace(hdrs[k]) + "\n")
	}
	signed := strings.Join(names, ";")
	q := req.URL.Query()
	qk := make([]string, 0, len(q))
	for k := range q {
		qk = append(qk, k)
	}
	sort.Strings(qk)
	var qs []string
	for _, k := range qk {
		for _, v := range q[k] {
			qs = append(qs, esc(k)+"="+esc(v))
		}
	}
	segs := strings.Split(req.URL.Path, "/")
	for i := range segs {
		segs[i] = esc(segs[i])
	}
	canon := strings.Join([]string{req.Method, strings.Join(segs, "/"), strings.Join(qs, "&"), ch.String(), signed, payload}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	h := sha256.Sum256([]byte(canon))
	sts := "AWS4-HMAC-SHA256\n" + amz + "\n" + scope + "\n" + hex.EncodeToString(h[:])
	k := mac([]byte("AWS4"+sk), day)
	k = mac(k, region)
	k = mac(k, "s3")
	k = mac(k, "aws4_request")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+ak+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac(k, sts)))
}

func esc(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func mac(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}
