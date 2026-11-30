package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUpDOBucketFlags(t *testing.T) {
	cf := filepath.Join(t.TempDir(), "do.env")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=k\nAWS_SECRET_ACCESS_KEY=s\n"), 0o600)
	str := func(s string) *string { return &s }
	var c Config
	// Off by default: nothing saved, no tw-hostd flags.
	if err := (doBucketFlags{str(""), str(""), str(""), str("")}).save(&c); err != nil || c.DOBucket != "" || c.doBucketHostdArgs() != nil {
		t.Fatalf("off: %v %+v", err, c)
	}
	if err := (doBucketFlags{str("s3://bkt/tw"), str(""), str(""), str("")}).save(&c); err == nil {
		t.Fatal("--do-bucket without credentials accepted")
	}
	if err := (doBucketFlags{str("s3://bkt/tw"), str("https://acct.r2.cloudflarestorage.com"), str("auto"), str(cf)}).save(&c); err != nil {
		t.Fatal(err)
	}
	want := []string{"-do-bucket", "s3://bkt/tw", "-do-bucket-credentials", cf, "-do-bucket-endpoint", "https://acct.r2.cloudflarestorage.com", "-do-bucket-region", "auto"}
	if got := c.doBucketHostdArgs(); !slices.Equal(got, want) {
		t.Fatalf("hostd args %v, want %v", got, want)
	}
	os.Chmod(cf, 0o644)
	if err := (doBucketFlags{str("s3://bkt/tw"), str(""), str(""), str(cf)}).save(&Config{}); err == nil || !strings.Contains(err.Error(), "readable by other users") {
		t.Fatalf("world-readable credentials: %v", err)
	}
	// --do-bucket "" turns it off again.
	if err := (doBucketFlags{str(""), str(""), str(""), str("")}).save(&c); err != nil || c.DOBucket != "" || c.DOBucketCredentials != "" {
		t.Fatalf("off again: %v %+v", err, c)
	}
}

func TestDOReplicationLine(t *testing.T) {
	if l := doReplicationLine("replicated", "s3://b/x/"); l != "" {
		t.Errorf("replicated: %q", l)
	}
	if l := doReplicationLine("bucket_unreachable", "renewal timed out"); !strings.Contains(l, "✗ DO storage bucket unreachable: renewal timed out") {
		t.Errorf("unreachable: %q", l)
	}
	if l := doReplicationLine("local", "pre-cluster"); !strings.Contains(l, "! DO storage on local disk") {
		t.Errorf("local: %q", l)
	}
}
