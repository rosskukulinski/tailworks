package gen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var macLine = regexp.MustCompile(`(?m)^.*MAC_KEY.*$`)

func genConfig(t *testing.T, tw string, mod func(*Options)) string {
	t.Helper()
	app := testApp(t, tw)
	dir := t.TempDir()
	o := Options{Dir: filepath.Join(dir, "i"), DOStorage: filepath.Join(dir, "do"), DeploymentID: "d1", Workload: "g"}
	if mod != nil {
		mod(&o)
	}
	res, err := Generate(app, o)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(res.Config)
	return strings.ReplaceAll(macLine.ReplaceAllString(string(b), "MAC"), dir, "DIR")
}

var testCluster = &Cluster{Bucket: "s3://bkt/tw/tn_1/g", Endpoint: "http://127.0.0.1:4567", Region: "us-east-1",
	AccessKeyID: "TWDOKEY", SecretAccessKey: "proxysecret", Key: strings.Repeat("ab", 32), StopTimeoutMs: 4000}

// TestClusterSection: with a bucket, the config gains exactly one line,
// the cluster section, pointing workerd at hostd's proxy with the proxy's
// credentials. Without one, there is no cluster section (and nothing else
// changes: the two configs are equal once that line is dropped).
func TestClusterSection(t *testing.T) {
	const tw = `{"tailnet":{"tags":["tag:ttest"],"objects":{}}}`
	plain := genConfig(t, tw, nil)
	if strings.Contains(plain, "cluster") {
		t.Fatalf("a config without a bucket mentions cluster:\n%s", plain)
	}
	withCl := genConfig(t, tw, func(o *Options) { o.Cluster = testCluster })
	want := `  cluster = (bucket = "s3://bkt/tw/tn_1/g", bucketOptions = ["aws_endpoint=http://127.0.0.1:4567", "aws_region=us-east-1", "aws_access_key_id=TWDOKEY", "aws_secret_access_key=proxysecret"], address = "127.0.0.1:0", key = "` + strings.Repeat("ab", 32) + `", stopTimeoutMs = 4000),` + "\n"
	if !strings.Contains(withCl, want) {
		t.Fatalf("cluster section missing or different; want\n%s\nin\n%s", want, withCl)
	}
	if strings.Replace(withCl, want, "", 1) != plain {
		t.Fatal("the cluster section is not the only difference")
	}
	div := genConfig(t, tw, func(o *Options) { c := *testCluster; c.TimeDivisor = 4; o.Cluster = &c })
	if !strings.Contains(div, "stopTimeoutMs = 4000, unsafeTimeDivisor = 4),") {
		t.Fatal("no unsafeTimeDivisor with TimeDivisor 4")
	}
	// The patched workerd's option (ADR-patched-workerd); never by default,
	// since a stock workerd refuses the field.
	if strings.Contains(withCl, "degradeOnLeaseLoss") {
		t.Fatal("degradeOnLeaseLoss without DegradeOnLeaseLoss")
	}
	deg := genConfig(t, tw, func(o *Options) { c := *testCluster; c.DegradeOnLeaseLoss = true; o.Cluster = &c })
	if !strings.Contains(deg, "stopTimeoutMs = 4000, degradeOnLeaseLoss = true),") {
		t.Fatal("no degradeOnLeaseLoss with DegradeOnLeaseLoss")
	}
	// The microVM tier keeps guest-local storage: no cluster section.
	guest := genConfig(t, `{"tier":"microvm","tailnet":{"tags":["tag:ttest"]}}`, func(o *Options) {
		o.Cluster = testCluster
		o.Guest = &GuestNet{Ingress: "*:8080", EgressObj: "10.0.0.1:1", EgressWL: "10.0.0.1:2", HostAPI: "10.0.0.1:3", DOStorage: "/run/do"}
	})
	if strings.Contains(guest, "cluster") {
		t.Fatal("a guest config has a cluster section")
	}
}

func TestHasDurableObjects(t *testing.T) {
	if HasDurableObjects(testApp(t, `{"tailnet":{"tags":["tag:ttest"]}}`)) {
		t.Error("a stateless Worker has Durable Objects")
	}
}
