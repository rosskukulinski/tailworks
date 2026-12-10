package dobucket

import (
	"errors"
	"net/http"
	"strings"
)

// Google Cloud Storage (gs://) through its XML API, with HMAC keys.
//
// workerd's cluster client talks S3 to hostd's proxy whatever the bucket
// (proxy.go), so the proxy, and the bucket check (check.go), translate what
// differs, as workerd's own Cloud Storage dialect does
// (server/cluster/gcs.rs):
//
//   - Cloud Storage doesn't apply If-Match or If-None-Match to a PUT. A
//     write's precondition is x-goog-if-generation-match: 0 for "no live
//     object" (If-None-Match: *), or the generation for "that write"
//     (If-Match).
//   - An object's version is its generation (x-goog-generation), not its
//     ETag. An MD5 ETag repeats for identical bytes, and a generation never
//     does. The proxy answers the generation as the ETag, so workerd's
//     If-Match on the next write names it. Listings already carry
//     <Generation>, which workerd prefers to <ETag>.
//   - Object metadata is x-goog-meta-*, not x-amz-meta-*.
//   - Reads ask for gzip, so an object stored with Content-Encoding: gzip
//     comes back as stored rather than decompressed, as S3 serves it.

// gcsEndpoint is Cloud Storage's XML API.
const gcsEndpoint = "https://storage.googleapis.com"

// errNoGeneration is an If-Match that names no generation. No live object
// can match it, so the proxy answers 412 without asking.
var errNoGeneration = errors.New("If-Match names no Cloud Storage generation")

// toBackend rewrites a request's headers for the bucket, before signing.
func (c *Config) toBackend(h http.Header, method string) error {
	if !c.GCS {
		return nil
	}
	if v := h.Get("If-Match"); v != "" {
		g := generation(v)
		if g == "" {
			return errNoGeneration
		}
		h.Set("X-Goog-If-Generation-Match", g)
	}
	if v := h.Get("If-None-Match"); v != "" {
		if strings.TrimSpace(v) == "*" {
			h.Set("X-Goog-If-Generation-Match", "0")
		} else if g := generation(v); g != "" {
			h.Set("X-Goog-If-Generation-Not-Match", g)
		}
	}
	h.Del("If-Match")
	h.Del("If-None-Match")
	for k, vs := range h {
		if name, ok := cutFold(k, "x-amz-meta-"); ok {
			delete(h, k)
			h["X-Goog-Meta-"+name] = vs
		}
	}
	if method == http.MethodGet || method == http.MethodHead {
		h.Set("Accept-Encoding", "gzip")
	}
	return nil
}

// fromBackend rewrites a response's headers for workerd.
func (c *Config) fromBackend(h http.Header) {
	if !c.GCS {
		return
	}
	if g := generation(h.Get("X-Goog-Generation")); g != "" {
		h.Set("ETag", `"`+g+`"`)
	}
	for k, vs := range h {
		if name, ok := cutFold(k, "x-goog-meta-"); ok {
			delete(h, k)
			h["X-Amz-Meta-"+name] = vs
		}
	}
}

// generation is v as a generation (digits, not 0), without quotes, or "".
func generation(v string) string {
	v = strings.Trim(strings.TrimPrefix(strings.TrimSpace(v), "W/"), `"`)
	if v == "" || strings.Trim(v, "0") == "" {
		return ""
	}
	for _, b := range []byte(v) {
		if b < '0' || b > '9' {
			return ""
		}
	}
	return v
}

func cutFold(s, prefix string) (string, bool) {
	if len(s) > len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return "", false
}
