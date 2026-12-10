package dobucket

import (
	"net/url"
	"testing"
)

func TestFingerprint(t *testing.T) {
	mk := func(bucket, ep string) *Config {
		t.Helper()
		c, err := Parse(bucket)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(ep)
		if err != nil {
			t.Fatal(err)
		}
		c.Endpoint = u
		return c
	}
	a := mk("s3://tw-do/prod", "https://acct.r2.cloudflarestorage.com")
	if got := a.Fingerprint(); len(got) != 16 {
		t.Fatalf("Fingerprint() = %q, want 16 hex digits", got)
	}
	same := mk("s3://tw-do/prod/", "HTTPS://ACCT.r2.cloudflarestorage.com")
	same.Region = "other"
	if a.Fingerprint() != same.Fingerprint() {
		t.Fatal("the same bucket, prefix and endpoint (other case, trailing slash, region) got another fingerprint")
	}
	for name, c := range map[string]*Config{
		"other prefix":   mk("s3://tw-do/staging", "https://acct.r2.cloudflarestorage.com"),
		"no prefix":      mk("s3://tw-do", "https://acct.r2.cloudflarestorage.com"),
		"other bucket":   mk("s3://tw-do2/prod", "https://acct.r2.cloudflarestorage.com"),
		"other endpoint": mk("s3://tw-do/prod", "https://nas.example:9000"),
		"gs://":          mk("gs://tw-do/prod", "https://acct.r2.cloudflarestorage.com"),
	} {
		if c.Fingerprint() == a.Fingerprint() {
			t.Errorf("%s: same fingerprint as the base bucket", name)
		}
	}
}
