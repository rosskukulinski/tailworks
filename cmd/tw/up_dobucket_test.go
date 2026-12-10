package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
)

func TestUpDOBucketFlags(t *testing.T) {
	cf := filepath.Join(t.TempDir(), "do.env")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=k\nAWS_SECRET_ACCESS_KEY=s\n"), 0o600)
	str := func(s string) *string { return &s }
	checks := 0
	defer func(f func(*dobucket.Config) error) { doBucketCheck = f }(doBucketCheck)
	doBucketCheck = func(*dobucket.Config) error { checks++; return nil }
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
	if checks != 1 {
		t.Fatalf("a new bucket was checked %d times, want once", checks)
	}
	// The same bucket again (a later tw up) isn't checked again.
	if err := (doBucketFlags{str("s3://bkt/tw"), str("https://acct.r2.cloudflarestorage.com"), str("auto"), str(cf)}).save(&c); err != nil || checks != 1 {
		t.Fatalf("same bucket: %v, checks %d", err, checks)
	}
	want := []string{"-do-bucket", "s3://bkt/tw", "-do-bucket-credentials", cf, "-do-bucket-endpoint", "https://acct.r2.cloudflarestorage.com", "-do-bucket-region", "auto"}
	if got := c.doBucketHostdArgs(); !slices.Equal(got, want) {
		t.Fatalf("hostd args %v, want %v", got, want)
	}
	os.Chmod(cf, 0o644)
	if err := (doBucketFlags{str("s3://bkt/tw"), str(""), str(""), str(cf)}).save(&Config{}); err == nil || !strings.Contains(err.Error(), "readable by other users") {
		t.Fatalf("world-readable credentials: %v", err)
	}
	// A bucket that fails the check isn't saved, and its code says why.
	os.Chmod(cf, 0o600)
	for kind, code := range map[dobucket.CheckKind]string{
		dobucket.CheckUnsupported: "do_bucket_unsupported",
		dobucket.CheckDenied:      "do_bucket_denied",
		dobucket.CheckUnreachable: "do_bucket_unreachable",
	} {
		doBucketCheck = func(*dobucket.Config) error { return &dobucket.CheckError{Kind: kind, Msg: "no"} }
		c2 := Config{}
		err := (doBucketFlags{str("s3://other/tw"), str(""), str(""), str(cf)}).save(&c2)
		var ce *cliErr
		if !errors.As(err, &ce) || ce.Code != code || c2.DOBucket != "" {
			t.Fatalf("%s: %v, saved %q; want %s and nothing saved", kind, err, c2.DOBucket, code)
		}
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

func TestDoctorDOBucket(t *testing.T) {
	cf := filepath.Join(t.TempDir(), "do.env")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=k\nAWS_SECRET_ACCESS_KEY=s\n"), 0o600)
	defer func(f func(*dobucket.Config) error) { doBucketCheck = f }(doBucketCheck)
	if st, _, _ := doctorDOBucket(&state{}); st != "skip" {
		t.Fatalf("no bucket: %s, want skip", st)
	}
	s := &state{Cfg: Config{DOBucket: "s3://bkt/tw", DOBucketEndpoint: "http://127.0.0.1:1", DOBucketCredentials: cf}}
	for kind, want := range map[dobucket.CheckKind]string{"": "ok", dobucket.CheckUnsupported: "fail", dobucket.CheckDenied: "fail", dobucket.CheckUnreachable: "warn"} {
		doBucketCheck = func(*dobucket.Config) error {
			if kind == "" {
				return nil
			}
			return &dobucket.CheckError{Kind: kind, Msg: "no"}
		}
		st, d, fix := doctorDOBucket(s)
		if st != want || (want != "ok" && fix == "") || !strings.Contains(d, "s3://bkt/tw/") {
			t.Fatalf("%q: %s %q fix %q, want %s with a fix", kind, st, d, fix, want)
		}
	}
}

// gs:// is Cloud Storage: its endpoint and signing region default for it.
func TestUpDOBucketGCS(t *testing.T) {
	cf := filepath.Join(t.TempDir(), "do.env")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=GOOG1\nAWS_SECRET_ACCESS_KEY=s\n"), 0o600)
	defer func(f func(*dobucket.Config) error) { doBucketCheck = f }(doBucketCheck)
	var got *dobucket.Config
	doBucketCheck = func(b *dobucket.Config) error { got = b; return nil }
	str := func(s string) *string { return &s }
	var c Config
	if err := (doBucketFlags{str("gs://bkt/tw"), str(""), str(""), str(cf)}).save(&c); err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.GCS || got.Endpoint.String() != "https://storage.googleapis.com" || got.Region != "auto" {
		t.Fatalf("checked %+v, want Cloud Storage at storage.googleapis.com, region auto", got)
	}
	if want := []string{"-do-bucket", "gs://bkt/tw", "-do-bucket-credentials", cf}; !slices.Equal(c.doBucketHostdArgs(), want) {
		t.Fatalf("hostd args %v, want %v", c.doBucketHostdArgs(), want)
	}
	// s3:// still defaults to us-east-1.
	if err := (doBucketFlags{str("s3://bkt/tw"), str(""), str(""), str(cf)}).save(&c); err != nil || got.GCS || got.Region != "us-east-1" {
		t.Fatalf("s3://: %v %+v", err, got)
	}
}
