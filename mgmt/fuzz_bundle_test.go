package mgmt_test

// Fuzz harnesses for mgmt's bundle readers (THREAT-MODEL.md B4, B6/B7: a
// tenant admin's deploy bundle is read by mgmt at the deploy, for
// placement, Durable Object fencing, cron, queue and container checks, and
// by hostd/bundle.Parse on every host it is placed on). mgmt's readers are
// partial on purpose (each reads one aspect and ignores the rest), so the
// oracle is not "both accept the same bundles" but:
//
//   - on a bundle hostd accepts, mgmt reads the same crons, containers,
//     queues, classes and config fields (a disagreement here means mgmt
//     places, fences or exposes a workload for a config hostd won't run);
//   - a bundle that BundleCrons, BundleContainers or BundleQueues refuses,
//     hostd refuses too: they share hostd's validators, so mgmt is never
//     the stricter one, except where its JSONC parser is (#922, FZ-02);
//   - mgmt reads the same files out of the tar as hostd does (FuzzBundleTar).
//
// Known today:
//
//   - #922 (FZ-02): mgmt parses JSONC with hujson, hostd with StripJSONC,
//     and StripJSONC accepts a few documents hujson refuses, so mgmt
//     refuses deploys hostd would run. Logged here; the finding is gated
//     (TW_FUZZ_STRICT=1) by hostd/bundle FuzzStripJSONC, which owns it.
//
// Known today and gated here (logged by default, fatal with TW_FUZZ_STRICT=1):
//
//   - #1005: mgmt reads tailworks.jsonc and wrangler.jsonc by base name, the
//     shallowest copy anywhere in the tar, while hostd reads only the root
//     entry; and mgmt reads a config out of a tar hostd's Unpack refuses
//     (an entry whose path escapes, a symlink).
//   - #1006: mgmt gunzips a bundle (the API allows "optionally gzipped"),
//     hostd's Unpack doesn't, so the deploy is accepted and fails on every
//     host. The seeds in testdata/fuzz/FuzzBundleTar reproduce all three.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/internal/container"
	"github.com/rosskukulinski/tailworks/internal/queuecfg"
	"github.com/rosskukulinski/tailworks/mgmt"
	"github.com/tailscale/hujson"
)

// strictf reports an oracle miss that is a known, filed finding: a log
// line by default, so `make test` stays green while the issue is open, and
// a failure with TW_FUZZ_STRICT=1 (the nightly fuzz run), so the gate can't
// rot. Fixing the finding drops the gate.
func strictf(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("TW_FUZZ_STRICT") != "" {
		t.Fatalf(format, args...)
	}
	t.Logf(format, args...)
}

// hujsonRefuses reports whether hujson (mgmt's JSONC parser) refuses a
// document; on a bundle hostd accepted, that is the #922 divergence.
func hujsonRefuses(b []byte) bool {
	_, err := hujson.Standardize(append([]byte(nil), b...))
	return err != nil
}

// FuzzBundleReaders: every mgmt reader on a bundle built from a fuzzed
// wrangler.jsonc and tailworks.jsonc; on a bundle hostd accepts, mgmt reads
// what hostd reads.
func FuzzBundleReaders(f *testing.F) {
	f.Add(`{"name":"w","main":"index.js","compatibility_date":"2026-04-01","durable_objects":{"bindings":[{"name":"ROOM","class_name":"Room"},{"name":"CACHE","class_name":"Cache"}]},"triggers":{"crons":["*/5 * * * *","0 3 * * 1"]},"queues":{"producers":[{"binding":"Q","queue":"jobs"}],"consumers":[{"queue":"jobs","max_batch_size":5}]},"containers":[{"class_name":"Room","image":"ghcr.io/x/y:1","max_instances":2}]}`,
		`{"tier":"microvm","tailnet":{"tags":["tag:app"],"objects":{"Room":{"tags":["tag:room"],"ttl":"10m"},"Cache":{"node":false,"egress":"workload","fence":"never"}}},"public":{"routes":["/*"]}}`)
	// Stateless to mgmt: the only class is fenced "never".
	f.Add(`{"name":"w","main":"index.js","durable_objects":{"bindings":[{"name":"ROOM","class_name":"Room"}]}}`,
		`{"tailnet":{"tags":["tag:app"],"objects":{"Room":{"tags":["tag:room"],"fence":"never"}}}}`)
	// Workflows keep state in the workload's DO storage.
	f.Add(`{"name":"w","main":"index.js","workflows":[{"name":"refund","binding":"REFUND","class_name":"Refund"}]}`, `{"tailnet":{"tags":["tag:app"]}}`)
	// Node runtime: no DOs, no crons.
	f.Add(`{"name":"w","main":"index.js"}`, `{"runtime":"node","main":"server.js","tailnet":{"tags":["tag:app"]},"node":{"listen":"unix"}}`)
	// JSONC both parsers read: comments and a trailing comma.
	f.Add("{\n  // the worker\n  \"name\": \"w\", \"main\": \"index.js\", /* crons */ \"triggers\": {\"crons\": [\"0 * * * *\",]},\n}", `{"tier":"process",}`)
	// #922: a line comment at EOF without a newline. StripJSONC accepts, hujson refuses.
	f.Add(`{"name":"w","main":"index.js"}`, `{"tier":"microvm"}//`)
	// tailworks.jsonc names a class without a binding: hostd refuses, mgmt calls it stateful.
	f.Add(`{"name":"w","main":"index.js"}`, `{"tailnet":{"objects":{"Ghost":{"tags":["tag:g"]}}}}`)
	// A field only mgmt reads, mistyped: mgmt refuses the deploy, hostd would run it.
	f.Add(`{"name":"w","main":"index.js"}`, `{"replicas":"two","tailnet":{"tags":["tag:app"]}}`)
	f.Add(`{"name":"w","main":"index.js","triggers":{"crons":["* * * * *","* * * * *"]}}`, ``)
	f.Add(``, ``)
	f.Add(`{"name":"w","main":"index.js","durable_objects":{"bindings":[{"name":"__TW_X","class_name":"Host_X"}]}}`, `{"tier":"vm"}`)
	f.Fuzz(func(t *testing.T, wrangler, tw string) {
		files := map[string][]byte{"index.js": []byte("export default {}"), "server.js": []byte("")}
		if wrangler != "" {
			files["wrangler.jsonc"] = []byte(wrangler)
		}
		if tw != "" {
			files["tailworks.jsonc"] = []byte(tw)
		}
		b, err := bundle.Pack(files)
		if err != nil {
			t.Fatal(err)
		}

		// Every reader runs on every bundle: none may panic.
		cfg, cfgErr := mgmt.BundleConfig(b)
		stateful, why := mgmt.BundleStateful(b)
		crons, cronsErr := mgmt.BundleCrons(b)
		ctrs, ctrsErr := mgmt.BundleContainers(b)
		queues, queuesErr := mgmt.BundleQueues(b)

		// BundleConfig is ParseTwConfig of the bundle's tailworks.jsonc, no more.
		if tw == "" {
			if cfgErr == nil {
				t.Fatalf("BundleConfig found a tailworks.jsonc in a bundle without one: %+v", cfg)
			}
		} else if direct, directErr := mgmt.ParseTwConfig([]byte(tw)); (cfgErr == nil) != (directErr == nil) || !reflect.DeepEqual(cfg, direct) {
			t.Fatalf("BundleConfig = %+v, %v\nParseTwConfig = %+v, %v", cfg, cfgErr, direct, directErr)
		}

		app, perr := bundle.Parse(files)
		if perr != nil {
			// hostd refuses the bundle; what mgmt's partial readers make of
			// it is compared to nothing. (mgmt accepting is expected: it
			// doesn't check main modules, binding names, …)
			return
		}
		// hostd accepts. mgmt's readers may refuse only where hujson does (#922).
		gap := hujsonRefuses([]byte(wrangler)) || (tw != "" && hujsonRefuses([]byte(tw)))
		refuses := func(what string, err error) bool {
			if err == nil {
				return false
			}
			if gap {
				t.Logf("%s refuses a bundle hostd accepts, because hujson refuses its JSONC (#922): %v", what, err)
				return true
			}
			t.Fatalf("%s refuses a bundle hostd accepts: %v\nwrangler.jsonc: %q\ntailworks.jsonc: %q", what, err, wrangler, tw)
			return true
		}

		if cfgErr != nil && tw != "" {
			var typeErr *json.UnmarshalTypeError
			switch {
			case gap:
				t.Logf("BundleConfig refuses a tailworks.jsonc hostd accepts, because hujson refuses it (#922): %v", cfgErr)
			case errors.As(cfgErr, &typeErr):
				// A field only mgmt reads (replicas, placement, fence, …) is
				// mistyped: mgmt refuses the deploy early, which is fine.
			default:
				t.Fatalf("BundleConfig refuses a tailworks.jsonc hostd accepts: %v\n%q", cfgErr, tw)
			}
		}
		if cfgErr == nil {
			// The fields both read.
			if cfg.Tier != app.Tier {
				t.Fatalf("tier: mgmt %q, hostd %q", cfg.Tier, app.Tier)
			}
			if (cfg.Runtime == "node") != (app.Runtime == bundle.RuntimeNode) {
				t.Fatalf("runtime: mgmt %q, hostd %q", cfg.Runtime, app.Runtime)
			}
			if !slices.Equal(cfg.Tailnet.Tags, app.WorkloadTags) {
				t.Fatalf("workload tags: mgmt %q, hostd %q", cfg.Tailnet.Tags, app.WorkloadTags)
			}
			if !reflect.DeepEqual(cfg.Public, app.Public) {
				t.Fatalf("public: mgmt %+v, hostd %+v", cfg.Public, app.Public)
			}
			// Every class mgmt mints keys for is a class hostd runs, with the
			// same tags and TTL, and with a node.
			for _, c := range cfg.Classes() {
				if c.Class == mgmt.WorkloadNamespace {
					if len(app.WorkloadTags) == 0 {
						t.Fatalf("mgmt lists the workload namespace, hostd has no workload tags")
					}
					continue
				}
				ac := app.Classes[c.Class]
				if ac == nil {
					t.Fatalf("mgmt lists class %q, hostd doesn't know it (hostd has %v)", c.Class, app.ClassNames())
				}
				if !slices.Equal(ac.Tags, c.Tags) || ac.TTL != c.TTL {
					t.Fatalf("class %s: mgmt tags %q ttl %q, hostd tags %q ttl %q", c.Class, c.Tags, c.TTL, ac.Tags, ac.TTL)
				}
				if !ac.Node {
					t.Fatalf("class %s: mgmt gives it a node, hostd marks it internal", c.Class)
				}
			}
			// Stateful: a DO class not fenced "never", or a Workflow.
			exempt := map[string]bool{}
			for name, o := range cfg.Tailnet.Objects {
				if o.Fence == "never" {
					exempt[name] = true
				}
			}
			want := len(app.Workflows) > 0
			for name := range app.Classes {
				if !exempt[name] {
					want = true
				}
			}
			switch {
			case strings.HasSuffix(why, "unreadable"):
				if !gap {
					t.Fatalf("BundleStateful calls a bundle hostd accepts %q", why)
				}
				t.Logf("BundleStateful can't read a bundle hostd accepts (#922): %q", why)
			case want && !stateful:
				t.Fatalf("BundleStateful = false for a workload with Durable Object state (classes %v, %d workflows): mgmt would move it without fencing", app.ClassNames(), len(app.Workflows))
			case stateful && !want && app.Runtime == bundle.RuntimeNode:
				// Conservative: a node app's wrangler.jsonc may still list
				// durable_objects hostd ignores (node apps have no DOs).
				t.Logf("BundleStateful = true (%s) for a node app hostd runs without Durable Objects", why)
			case stateful && !want:
				t.Fatalf("BundleStateful = true (%s) for a workload hostd runs without Durable Object state (classes %v)", why, app.ClassNames())
			}
		}
		if !refuses("BundleCrons", cronsErr) && !slices.Equal(crons, app.Crons) {
			t.Fatalf("crons: mgmt %q, hostd %q", crons, app.Crons)
		}
		if !refuses("BundleContainers", ctrsErr) {
			want := make([]container.Class, 0, len(app.Containers))
			for _, c := range app.Containers {
				want = append(want, c)
			}
			sort.Slice(want, func(i, j int) bool { return want[i].Class < want[j].Class })
			if len(ctrs) != 0 || len(want) != 0 {
				if !reflect.DeepEqual(ctrs, want) {
					t.Fatalf("containers: mgmt %+v, hostd %+v", ctrs, want)
				}
			}
		}
		if !refuses("BundleQueues", queuesErr) && !reflect.DeepEqual(queues, app.Queues) {
			t.Fatalf("queues: mgmt %+v, hostd %+v", queues, app.Queues)
		}
	})
}

// readers is what every mgmt reader makes of one bundle.
type readers struct {
	cfg       *mgmt.TwConfig
	cfgErr    bool
	stateful  bool
	why       string
	crons     []string
	cronsErr  bool
	ctrs      []container.Class
	ctrsErr   bool
	queues    *queuecfg.Config
	queuesErr bool
}

func readAll(b []byte) readers {
	var r readers
	var err error
	r.cfg, err = mgmt.BundleConfig(b)
	r.cfgErr = err != nil
	r.stateful, r.why = mgmt.BundleStateful(b)
	r.crons, err = mgmt.BundleCrons(b)
	r.cronsErr = err != nil
	r.ctrs, err = mgmt.BundleContainers(b)
	r.ctrsErr = err != nil
	r.queues, err = mgmt.BundleQueues(b)
	r.queuesErr = err != nil
	if len(r.crons) == 0 {
		r.crons = nil
	}
	if len(r.ctrs) == 0 {
		r.ctrs = nil
	}
	return r
}

// configFound reports whether any reader got a config out of the bundle.
func (r readers) configFound() bool {
	return !r.cfgErr || len(r.crons) > 0 || len(r.ctrs) > 0 || r.queues != nil
}

func gzipped(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func packTar(entries []tar.Header, data map[string][]byte) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(data[h.Name]))
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		tw.WriteHeader(&h)
		if h.Typeflag == tar.TypeReg {
			tw.Write(data[h.Name])
		}
	}
	tw.Close()
	return buf.Bytes()
}

// FuzzBundleTar: the tar and gzip layer. Every reader survives any bytes;
// a gzipped bundle reads as its plain form; and on a tar hostd accepts,
// mgmt reads exactly the root-level config files hostd's Parse reads, while
// on a tar hostd refuses, mgmt reads no config at all (#1005, #1006).
func FuzzBundleTar(f *testing.F) {
	wr := []byte(`{"name":"w","main":"index.js","triggers":{"crons":["0 * * * *"]}}`)
	tc := []byte(`{"tier":"microvm","tailnet":{"tags":["tag:app"]}}`)
	plain := map[string][]byte{"wrangler.jsonc": wr, "tailworks.jsonc": tc, "index.js": []byte("export default {}")}
	pb, _ := bundle.Pack(plain)
	f.Add(pb)
	f.Add(gzipped(pb)) // mgmt reads it, hostd's Unpack doesn't (#1006)
	// A nested copy: hostd ignores app/tailworks.jsonc, mgmt reads it (#1005).
	f.Add(packTar([]tar.Header{{Name: "app/", Typeflag: tar.TypeDir}, {Name: "app/tailworks.jsonc", Typeflag: tar.TypeReg}, {Name: "app/wrangler.jsonc", Typeflag: tar.TypeReg}, {Name: "index.js", Typeflag: tar.TypeReg}},
		map[string][]byte{"app/tailworks.jsonc": tc, "app/wrangler.jsonc": wr, "index.js": []byte("x")}))
	// A path that escapes: hostd refuses the bundle, mgmt reads its config (#1005).
	f.Add(packTar([]tar.Header{{Name: "../tailworks.jsonc", Typeflag: tar.TypeReg}, {Name: "./wrangler.jsonc", Typeflag: tar.TypeReg}},
		map[string][]byte{"../tailworks.jsonc": tc, "./wrangler.jsonc": wr}))
	// A symlink: hostd refuses, mgmt skips it and reads the rest (#1005).
	f.Add(packTar([]tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, {Name: "tailworks.jsonc", Typeflag: tar.TypeReg}},
		map[string][]byte{"tailworks.jsonc": tc}))
	// A root copy shadows a nested one in both.
	f.Add(packTar([]tar.Header{{Name: "a/tailworks.jsonc", Typeflag: tar.TypeReg}, {Name: "tailworks.jsonc", Typeflag: tar.TypeReg}},
		map[string][]byte{"a/tailworks.jsonc": []byte(`{"tier":"process"}`), "tailworks.jsonc": tc}))
	f.Add([]byte{})
	f.Add([]byte{0x1f, 0x8b, 0x08})
	f.Add(bytes.Repeat([]byte{0}, 1024))
	f.Fuzz(func(t *testing.T, b []byte) {
		r := readAll(b)
		if !(len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b) {
			if gz := readAll(gzipped(b)); !reflect.DeepEqual(r, gz) {
				t.Fatalf("a gzipped bundle reads differently from the plain one:\n%+v\n%+v", r, gz)
			}
		}
		files, uerr := bundle.Unpack(b)
		if uerr != nil {
			if r.configFound() {
				issue := "#1005"
				if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
					issue = "#1006, gzip"
				}
				strictf(t, "hostd's Unpack refuses this tar (%v) but mgmt reads a config out of it (%s): config err %v, crons %q, containers %d, queues %v", uerr, issue, r.cfgErr, r.crons, len(r.ctrs), r.queues)
			}
			return
		}
		// hostd reads the root entries only; mgmt must read the same ones.
		root := map[string][]byte{}
		for _, n := range []string{"tailworks.jsonc", "wrangler.jsonc", "wrangler.json", "wrangler.toml"} {
			if fb, ok := files[n]; ok {
				root[n] = fb
			}
		}
		rb, err := bundle.Pack(root)
		if err != nil {
			t.Fatal(err)
		}
		if want := readAll(rb); !reflect.DeepEqual(r, want) {
			names := make([]string, 0, len(files))
			for n := range files {
				names = append(names, n)
			}
			sort.Strings(names)
			strictf(t, "mgmt reads other files than hostd from this tar (#1005): entries %q\nmgmt saw:   %+v\nroot files: %+v", names, r, want)
		}
	})
}
