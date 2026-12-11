package hostd

import (
	"net/url"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/internal/features"
)

// A host with -do-bucket advertises its bucket's fingerprint, so mgmt
// moves replicated workloads only between hosts on the same bucket
// (mgmt/dofailover.go); a host without one advertises none.
func TestFeaturesDOBucket(t *testing.T) {
	b, err := dobucket.Parse("s3://tw-do/prod")
	if err != nil {
		t.Fatal(err)
	}
	b.Endpoint, _ = url.Parse("https://acct.r2.cloudflarestorage.com")
	h := &Host{cfg: Config{DOBucket: b}}
	if got, want := features.DOBucket(h.features()), features.DOBucketPrefix+b.Fingerprint(); got != want {
		t.Fatalf("features: %v, want %s", h.features(), want)
	}
	if f := features.DOBucket((&Host{}).features()); f != "" {
		t.Fatalf("no bucket, but advertises %s", f)
	}
}
