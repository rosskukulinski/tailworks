package dobucket

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Fingerprint names this bucket and prefix without revealing them: the
// first 16 hex digits of a SHA-256 over the scheme, the endpoint's
// scheme and host, the bucket and the prefix. hostd advertises it as the
// feature "do-bucket:<fingerprint>" (internal/features), so mgmt moves a
// replicated workload only to a host that replicates to the same place
// (mgmt/dofailover.go). Credentials and the region are not part of it:
// hosts may hold different keys for one bucket.
//
// Two hosts that reach one bucket through different endpoint URLs get
// different fingerprints, and mgmt won't move replicated workloads
// between them. That errs on the safe side; docs/do-replication.md asks
// for the same -do-bucket-endpoint on every host.
func (c *Config) Fingerprint() string {
	scheme := "s3"
	if c.GCS {
		scheme = "gs"
	}
	ep := ""
	if c.Endpoint != nil {
		ep = strings.ToLower(c.Endpoint.Scheme + "://" + c.Endpoint.Host)
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{"tw-do-bucket/v1", scheme, ep, c.Bucket, c.Prefix}, "\x00")))
	return hex.EncodeToString(sum[:8])
}
