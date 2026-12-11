// Package dobucket is the operator's bucket for replicated Durable Object
// storage (workerd's experimental cluster mode, ADR-056): the
// tw-hostd flags that name it, its credentials, and the loopback S3 proxy
// through which a workload's workerd reaches it (proxy.go).
//
// Operators bring the bucket. tailworks never ships, bundles or runs
// S3-compatible storage. Without -do-bucket nothing here runs and DO
// storage stays on the host's disk, as before.
package dobucket

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/rosskukulinski/tailworks/hostd/r2"
)

// Flags are tw-hostd's DO bucket flags.
type Flags struct {
	Bucket      string
	Endpoint    string
	Region      string
	Credentials string
	// TimeDivisor is workerd's unsafeTimeDivisor: tests only.
	TimeDivisor int
}

// Register adds the flags to fs.
func (f *Flags) Register(fs *flag.FlagSet) {
	fs.StringVar(&f.Bucket, "do-bucket", "", "replicate Durable Object storage to this bucket: s3://bucket[/prefix] (S3-compatible), or gs://bucket[/prefix] (Google Cloud Storage, with HMAC keys) (workerd's experimental cluster mode; each workload under <prefix>/<tenant>/<workload>/; docs/do-replication.md). Default: DO storage stays on this host's disk")
	fs.StringVar(&f.Endpoint, "do-bucket-endpoint", "", "-do-bucket: the endpoint URL, e.g. https://<account>.r2.cloudflarestorage.com (default https://s3.<region>.amazonaws.com; gs://: https://storage.googleapis.com)")
	fs.StringVar(&f.Region, "do-bucket-region", "", "-do-bucket: signing region (default us-east-1; R2 and gs://: auto)")
	fs.StringVar(&f.Credentials, "do-bucket-credentials", "", "-do-bucket: 0600 file of AWS_ACCESS_KEY_ID=, AWS_SECRET_ACCESS_KEY= (and AWS_SESSION_TOKEN=) lines, reread when it changes; only tw-hostd reads it, never workerd (default: those variables in tw-hostd's environment)")
	fs.IntVar(&f.TimeDivisor, "do-cluster-time-divisor", 1, "-do-bucket, tests only: workerd's unsafeTimeDivisor (shortens its 20 s node lease; bucket stalls past the shortened bounds stop the workload)")
}

// Open returns the configured bucket, or nil when -do-bucket is not set.
// getenv reads tw-hostd's environment.
func (f *Flags) Open(getenv func(string) string) (*Config, error) {
	if f.Bucket == "" {
		if f.Endpoint != "" || f.Credentials != "" {
			return nil, errors.New("-do-bucket-endpoint and -do-bucket-credentials need -do-bucket")
		}
		return nil, nil
	}
	c, err := Parse(f.Bucket)
	if err != nil {
		return nil, err
	}
	c.Region = f.Region
	if c.Region == "" {
		c.Region = "us-east-1"
		if c.GCS {
			c.Region = "auto"
		}
	}
	ep := f.Endpoint
	switch {
	case ep != "":
	case c.GCS:
		ep = gcsEndpoint
	default:
		ep = "https://s3." + c.Region + ".amazonaws.com"
	}
	u, err := url.Parse(ep)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || strings.Trim(u.Path, "/") != "" {
		return nil, errors.New("-do-bucket-endpoint: want http(s)://host[:port], without a path, credentials or a query")
	}
	c.Endpoint = u
	if f.TimeDivisor < 1 || f.TimeDivisor > 1000 {
		return nil, errors.New("-do-cluster-time-divisor: want 1..1000")
	}
	c.TimeDivisor = f.TimeDivisor
	c.credsFile, c.getenv = f.Credentials, getenv
	if c.credsFile != "" {
		fi, err := os.Stat(c.credsFile)
		if err != nil {
			return nil, fmt.Errorf("-do-bucket-credentials: %w", err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("-do-bucket-credentials %s is readable by other users: chmod 600 it", c.credsFile)
		}
	}
	if _, err := c.Credentials(); err != nil {
		return nil, err
	}
	return c, nil
}

// Config is the bucket.
type Config struct {
	Bucket string
	// Prefix is "" or ends in "/".
	Prefix   string
	Region   string
	Endpoint *url.URL
	// TimeDivisor is workerd's unsafeTimeDivisor (1 outside tests).
	TimeDivisor int

	// GCS: the bucket is Google Cloud Storage (gs://), reached through its
	// XML API with HMAC keys. workerd still speaks S3 to the proxy, which
	// translates conditions and versions (gcs.go).
	GCS bool

	credsFile string
	getenv    func(string) string

	mu    sync.Mutex
	creds r2.Credentials
	mtime int64
}

var bucketRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// Parse reads s3://bucket[/prefix] or gs://bucket[/prefix].
func Parse(s string) (*Config, error) {
	gcs := false
	rest, ok := strings.CutPrefix(s, "s3://")
	if !ok {
		rest, gcs = strings.CutPrefix(s, "gs://")
	}
	if !ok && !gcs {
		return nil, fmt.Errorf("-do-bucket %q: want s3://bucket[/prefix] or gs://bucket[/prefix]", s)
	}
	b, p, _ := strings.Cut(rest, "/")
	if !bucketRE.MatchString(b) {
		return nil, fmt.Errorf("-do-bucket %q: %q is not an S3 bucket name", s, b)
	}
	p = strings.Trim(p, "/")
	for _, seg := range strings.Split(p, "/") {
		if p != "" && !segRE.MatchString(seg) {
			return nil, fmt.Errorf("-do-bucket %q: prefix segment %q: want letters, digits, '.', '_' or '-'", s, seg)
		}
	}
	if p != "" {
		p += "/"
	}
	return &Config{Bucket: b, Prefix: p, GCS: gcs}, nil
}

var segRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// String is the bucket as the operator gave it.
func (c *Config) String() string {
	return c.URL(c.Prefix) + " at " + c.Endpoint.Redacted()
}

// URL is the bucket's URL, s3:// or gs://, with path p.
func (c *Config) URL(p string) string {
	if c.GCS {
		return "gs://" + c.Bucket + "/" + p
	}
	return "s3://" + c.Bucket + "/" + p
}

// Scope is a workload's key prefix in the bucket, without the trailing
// slash: <prefix><tenant>/<workload>. Every key its workerd may touch
// starts with Scope + "/".
func (c *Config) Scope(tenant, workload string) (string, error) {
	if !segRE.MatchString(tenant) || !segRE.MatchString(workload) {
		return "", fmt.Errorf("dobucket: tenant %q or workload %q can't be a bucket prefix", tenant, workload)
	}
	return c.Prefix + tenant + "/" + workload, nil
}

// Credentials are the bucket's credentials: the file's (reread when its
// modification time changes; a file caught mid-write keeps the last good
// ones), else tw-hostd's environment.
func (c *Config) Credentials() (r2.Credentials, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.credsFile == "" {
		if c.creds.AccessKeyID == "" && c.getenv != nil {
			c.creds = credsFrom(c.getenv)
		}
		if c.creds.AccessKeyID == "" || c.creds.SecretAccessKey == "" {
			return r2.Credentials{}, errors.New("-do-bucket: no credentials (set -do-bucket-credentials, or AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY in tw-hostd's environment)")
		}
		return c.creds, nil
	}
	fi, err := os.Stat(c.credsFile)
	if err == nil && fi.ModTime().UnixNano() != c.mtime {
		if m, err := readEnvFile(c.credsFile); err == nil {
			if n := credsFrom(func(k string) string { return m[k] }); n.AccessKeyID != "" && n.SecretAccessKey != "" {
				c.creds, c.mtime = n, fi.ModTime().UnixNano()
			}
		}
	}
	if c.creds.AccessKeyID == "" || c.creds.SecretAccessKey == "" {
		return r2.Credentials{}, fmt.Errorf("-do-bucket-credentials %s: no AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY", c.credsFile)
	}
	return c.creds, nil
}

func credsFrom(env func(string) string) r2.Credentials {
	return r2.Credentials{AccessKeyID: env("AWS_ACCESS_KEY_ID"), SecretAccessKey: env("AWS_SECRET_ACCESS_KEY"), SessionToken: env("AWS_SESSION_TOKEN")}
}

func readEnvFile(p string) (map[string]string, error) {
	fh, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(l, "export "), "=")
		if !ok {
			continue
		}
		m[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return m, sc.Err()
}
