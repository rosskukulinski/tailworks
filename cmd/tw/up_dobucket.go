package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/internal/hostdrun"
)

// tw up's replicated Durable Object storage flags (ADR-056,
// docs/do-replication.md): the operator's S3-compatible bucket, passed to
// the host agent (tw-hostd -do-bucket …, or the embedded one) and kept in
// tw.json like every other tw up flag (up_saved.go). The credentials stay
// in their file: tw.json keeps its path only. --do-bucket "" turns it off.
type doBucketFlags struct {
	bucket, endpoint, region, creds *string
}

func addDOBucketFlags(f *flags) doBucketFlags {
	f.group(upGroupDOBucket,
		"do-bucket",
		"do-bucket-endpoint",
		"do-bucket-region",
		"do-bucket-credentials",
	)
	return doBucketFlags{
		bucket:   f.String("do-bucket", "", "replicate Durable Object storage to your bucket: s3://bucket[/prefix] (R2, S3, or a server with conditional writes) or gs://bucket[/prefix] (Google Cloud Storage, HMAC keys); workerd's experimental cluster mode; docs/do-replication.md. Default: DO storage stays on this machine's disk"),
		endpoint: f.String("do-bucket-endpoint", "", "--do-bucket: its endpoint URL, e.g. https://<account>.r2.cloudflarestorage.com (default AWS S3 in --do-bucket-region; gs://: https://storage.googleapis.com)"),
		region:   f.String("do-bucket-region", "", "--do-bucket: signing region (default us-east-1; R2 and gs://: auto)"),
		creds:    f.String("do-bucket-credentials", "", "--do-bucket: 0600 file of AWS_ACCESS_KEY_ID= and AWS_SECRET_ACCESS_KEY= lines (gs://: an HMAC key's access ID and secret; tw.json keeps only its path; workerd never sees it)"),
	}
}

// save validates the flags and records them in c.
func (df doBucketFlags) save(c *Config) error {
	b := strings.TrimSpace(*df.bucket)
	if b == "" {
		if *df.endpoint != "" || *df.creds != "" {
			return fail("bad_request", "--do-bucket-endpoint and --do-bucket-credentials need --do-bucket")
		}
		c.DOBucket, c.DOBucketEndpoint, c.DOBucketRegion, c.DOBucketCredentials = "", "", "", ""
		return nil
	}
	if *df.creds == "" {
		return fail("bad_request", "--do-bucket needs --do-bucket-credentials <file> (AWS_ACCESS_KEY_ID= and AWS_SECRET_ACCESS_KEY= lines, mode 0600)")
	}
	creds, err := filepath.Abs(*df.creds)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(creds); err == nil && fi.Mode().Perm()&0o077 != 0 {
		return fail("credential_file_insecure", "--do-bucket-credentials "+creds+" is readable by other users").withFix("chmod 600 " + creds)
	}
	next := Config{DOBucket: b, DOBucketEndpoint: *df.endpoint, DOBucketRegion: *df.region, DOBucketCredentials: creds}
	bc, err := next.doBucketFlags().Open(os.Getenv)
	if err != nil {
		return fail("bad_request", err.Error())
	}
	// A new or changed bucket is checked before it is saved, so a server
	// that can't fence (racing conditional writes both win) is refused here
	// rather than found out by a takeover. The same bucket on a later tw up
	// isn't checked again (tw doctor does).
	if next.DOBucket != c.DOBucket || next.DOBucketEndpoint != c.DOBucketEndpoint || next.DOBucketRegion != c.DOBucketRegion || next.DOBucketCredentials != c.DOBucketCredentials {
		if err := doBucketCheckErr(doBucketCheck(bc)); err != nil {
			return err
		}
	}
	c.DOBucket, c.DOBucketEndpoint, c.DOBucketRegion, c.DOBucketCredentials = next.DOBucket, next.DOBucketEndpoint, next.DOBucketRegion, next.DOBucketCredentials
	return nil
}

func (c Config) doBucketFlags() *dobucket.Flags {
	// An empty region is Open's default for the scheme (us-east-1; gs://: auto).
	return &dobucket.Flags{Bucket: c.DOBucket, Endpoint: c.DOBucketEndpoint, Region: c.DOBucketRegion, Credentials: c.DOBucketCredentials, TimeDivisor: 1}
}

// doBucketHostdArgs are tw-hostd's flags for it (--separate-host).
func (c Config) doBucketHostdArgs() []string {
	if c.DOBucket == "" {
		return nil
	}
	args := []string{"-do-bucket", c.DOBucket, "-do-bucket-credentials", c.DOBucketCredentials}
	if c.DOBucketEndpoint != "" {
		args = append(args, "-do-bucket-endpoint", c.DOBucketEndpoint)
	}
	if c.DOBucketRegion != "" {
		args = append(args, "-do-bucket-region", c.DOBucketRegion)
	}
	return args
}

// doBucketSingle sets it on the embedded host (single process).
func (c Config) doBucketSingle(ho *hostdrun.Options) error {
	if c.DOBucket == "" {
		return nil
	}
	b, err := c.doBucketFlags().Open(os.Getenv)
	if err != nil {
		return fail("bad_request", "tw.json do-bucket: "+err.Error())
	}
	ho.DOBucket = b
	return nil
}

// keepSavedDOBucket keeps the saved bucket on a later tw up (up_saved.go).
func keepSavedDOBucket(keep func(name, saved string), c Config) {
	keep("do-bucket", c.DOBucket)
	keep("do-bucket-endpoint", c.DOBucketEndpoint)
	keep("do-bucket-region", c.DOBucketRegion)
	keep("do-bucket-credentials", c.DOBucketCredentials)
}

// doBucketCheck runs hostd's bucket check (hostd/dobucket/check.go); tests
// replace it.
var doBucketCheck = func(bc *dobucket.Config) error { return bc.Check(context.Background()) }

// doBucketCheckErr is a failed check as tw's error (docs/errors.md).
func doBucketCheckErr(err error) error {
	if err == nil {
		return nil
	}
	const recipes = "see docs/do-replication.md#which-buckets-work"
	switch {
	case dobucket.IsCheckKind(err, dobucket.CheckUnsupported):
		return fail("do_bucket_unsupported", "--do-bucket: "+err.Error()).withFix("use a bucket that passes (Cloudflare R2, AWS S3, gs:// for Google Cloud Storage, or a self-hosted server with atomic conditional writes); " + recipes)
	case dobucket.IsCheckKind(err, dobucket.CheckDenied):
		return fail("do_bucket_denied", "--do-bucket: "+err.Error()).withFix("check the bucket name, --do-bucket-endpoint, --do-bucket-region and the keys in --do-bucket-credentials; " + recipes)
	}
	return fail("do_bucket_unreachable", "--do-bucket: "+err.Error()).withFix("check that this machine reaches --do-bucket-endpoint, then run tw up again")
}
