package r2

import (
	"net/http"
	"strings"
	"time"
)

// UnsignedPayload is SigV4's payload hash for a body that isn't hashed.
const UnsignedPayload = unsignedPayload

// SignV4 signs req for S3 in region at now (see signV4). hostd's DO bucket
// proxy (hostd/dobucket) re-signs workerd's requests with it.
func SignV4(req *http.Request, c Credentials, region, payloadHash string, now time.Time) {
	signV4(req, c, region, "s3", payloadHash, now)
}

// EscapePath is p as SigV4 canonicalizes an S3 path: each segment
// percent-encoded once, slashes kept. A request sent with it as its raw
// path signs and travels the same bytes.
func EscapePath(p string) string {
	if p == "" {
		return "/"
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = awsEscape(s)
	}
	return strings.Join(segs, "/")
}
