package main

import (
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
		bucket:   f.String("do-bucket", "", "replicate Durable Object storage to your S3-compatible bucket, s3://bucket[/prefix] (R2, S3, or a server with conditional writes; workerd's experimental cluster mode; docs/do-replication.md). Default: DO storage stays on this machine's disk"),
		endpoint: f.String("do-bucket-endpoint", "", "--do-bucket: its S3 endpoint URL, e.g. https://<account>.r2.cloudflarestorage.com (default AWS S3 in --do-bucket-region)"),
		region:   f.String("do-bucket-region", "", "--do-bucket: signing region (default us-east-1; R2: auto)"),
		creds:    f.String("do-bucket-credentials", "", "--do-bucket: 0600 file of AWS_ACCESS_KEY_ID= and AWS_SECRET_ACCESS_KEY= lines (tw.json keeps only its path; workerd never sees it)"),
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
	if _, err := next.doBucketFlags().Open(os.Getenv); err != nil {
		return fail("bad_request", err.Error())
	}
	c.DOBucket, c.DOBucketEndpoint, c.DOBucketRegion, c.DOBucketCredentials = next.DOBucket, next.DOBucketEndpoint, next.DOBucketRegion, next.DOBucketCredentials
	return nil
}

func (c Config) doBucketFlags() *dobucket.Flags {
	region := c.DOBucketRegion
	if region == "" {
		region = "us-east-1"
	}
	return &dobucket.Flags{Bucket: c.DOBucket, Endpoint: c.DOBucketEndpoint, Region: region, Credentials: c.DOBucketCredentials, TimeDivisor: 1}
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
