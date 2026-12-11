package features

import "strings"

// DOBucketPrefix starts the feature of a host that replicates Durable
// Object storage to a bucket (tw-hostd -do-bucket, ADR-056):
// "do-bucket:<fingerprint>" (hostd/dobucket Config.Fingerprint). It
// depends on the host's flags, not its build, so hostd adds it itself.
// mgmt requires the old host's value when it moves a replicated workload
// (mgmt/dofailover.go), so the objects restore from the same bucket.
const DOBucketPrefix = "do-bucket:"

// DOBucket is the do-bucket feature in fs ("" = none).
func DOBucket(fs []string) string {
	for _, f := range fs {
		if strings.HasPrefix(f, DOBucketPrefix) {
			return f
		}
	}
	return ""
}
