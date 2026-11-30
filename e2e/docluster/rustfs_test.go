//go:build e2edocluster

package docluster

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/e2e/chaoskit"
)

// rustfsImage is the S3-compatible server the suite runs against. It is a
// test fixture only: tailworks never ships, bundles or runs S3-compatible
// storage (operators bring their own bucket, ADR-056 Q7). The
// tag is pinned to the digest it had when the suite was written;
// RUSTFS_IMAGE overrides it to try another release.
const rustfsImage = "rustfs/rustfs:1.0.7@sha256:69bd3c4d8d79b74723bfd68c9fbd9085155d4d4b44a5a136d87502f3075cc68c"

// Test credentials for the throwaway server. Nothing else uses them.
const (
	rustfsKey    = "twdoclusteraccess"
	rustfsSecret = "twdoclustersecret0123456789abcdef"
)

// rustfs is one RustFS container the test started.
type rustfs struct {
	c           *chaoskit.Container // nil for a TW_DOC_S3_ENDPOINT server
	addr        string              // host:port of its S3 API
	key, secret string
	paused      bool
}

func (r *rustfs) where() string {
	if r.c == nil {
		return "external " + r.addr
	}
	return "local RustFS container " + r.addr
}

// needContainer skips a case that has to stop the server itself.
func (r *rustfs) needContainer(t *testing.T) {
	t.Helper()
	if r.c == nil {
		t.Skip("this case pauses the bucket server, so it needs the RustFS container, not TW_DOC_S3_ENDPOINT")
	}
}

// startRustFS starts RustFS in Docker, or skips the test when Docker isn't
// there. The container is removed when the test ends; its log is kept in
// the test's artifact directory.
func startRustFS(t *testing.T) *rustfs {
	t.Helper()
	if ep := os.Getenv("TW_DOC_S3_ENDPOINT"); ep != "" {
		// An S3-compatible server someone else runs (for example RustFS
		// on another machine on the tailnet, for item 7's cross-machine
		// figure): host:port, plain HTTP, with TW_DOC_S3_KEY/_SECRET.
		return &rustfs{addr: strings.TrimPrefix(ep, "http://"), key: os.Getenv("TW_DOC_S3_KEY"), secret: os.Getenv("TW_DOC_S3_SECRET")}
	}
	ctx := chaoskit.DockerContext()
	if err := chaoskit.HasDocker(ctx); err != nil {
		t.Skipf("e2e-do-cluster needs Docker for its RustFS fixture (a test-only S3-compatible server): %v", err)
	}
	img := rustfsImage
	if v := os.Getenv("RUSTFS_IMAGE"); v != "" {
		img = v
	}
	c, err := chaoskit.Run(ctx, "-p", "127.0.0.1::9000",
		"-e", "RUSTFS_ACCESS_KEY="+rustfsKey,
		"-e", "RUSTFS_SECRET_KEY="+rustfsSecret,
		"-e", "RUSTFS_CONSOLE_ENABLE=false",
		img)
	if err != nil {
		t.Fatalf("start RustFS: %v", err)
	}
	t.Cleanup(func() {
		os.WriteFile(filepath.Join(artifactDir(t), "rustfs.log"), c.Logs(), 0o600)
		c.Remove()
	})
	addr, err := c.Port("9000/tcp")
	if err != nil {
		t.Fatal(err)
	}
	r := &rustfs{c: c, addr: addr, key: rustfsKey, secret: rustfsSecret}
	// Ready once it answers a signed request.
	cl := r.client("probe")
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, _, err := cl.do("GET", "", nil, nil, nil)
		if err == nil && resp.StatusCode < 500 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("RustFS did not start: %v\n%s", err, c.Logs())
		}
		time.Sleep(250 * time.Millisecond)
	}
	return r
}

func (r *rustfs) client(bucket string) *s3c {
	return &s3c{endpoint: "http://" + r.addr, bucket: bucket, key: r.key, sec: r.secret}
}

// bucket creates a bucket (named for the test) and returns a client for it.
func (r *rustfs) bucket(t *testing.T, name string) *s3c {
	t.Helper()
	if r.c == nil {
		// A TW_DOC_S3_ENDPOINT server outlives the run: a fresh bucket each
		// time, so keys left by an earlier run don't fail the conditional
		// creates.
		name += "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	c := r.client(name)
	if err := c.createBucket(); err != nil {
		t.Fatal(err)
	}
	return c
}

// pause and unpause freeze the whole server (docker pause): connections
// stay open and nothing answers, which is what a stalled bucket looks like.
func (r *rustfs) pause(t *testing.T) {
	t.Helper()
	r.dockerCmd(t, "pause")
	r.paused = true
}

func (r *rustfs) unpause(t *testing.T) {
	t.Helper()
	if r.paused {
		r.dockerCmd(t, "unpause")
		r.paused = false
	}
}

func (r *rustfs) dockerCmd(t *testing.T, verb string) {
	args := []string{verb, r.c.ID}
	if r.c.Context != "" {
		args = append([]string{"--context", r.c.Context}, args...)
	}
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("docker %s: %v: %s", verb, err, strings.TrimSpace(string(out)))
	}
}
