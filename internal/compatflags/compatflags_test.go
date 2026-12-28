package compatflags

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/internal/version"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

func TestFilter(t *testing.T) {
	if !slices.IsSorted(Experimental) || len(slices.Compact(slices.Clone(Experimental))) != len(Experimental) {
		t.Fatalf("Experimental must be sorted and unique: %v", Experimental)
	}
	got := Filter([]string{"nodejs_compat", "unsafe_module", "nodejs_als", "rtti_api", "unsafe_module", "precise_timers"})
	if want := []string{"precise_timers", "rtti_api", "unsafe_module"}; !slices.Equal(got, want) {
		t.Fatalf("Filter = %v, want %v", got, want)
	}
	if Filter([]string{"nodejs_compat"}) != nil || Filter(nil) != nil {
		t.Fatal("Filter of stable flags must be nil")
	}
	if !IsExperimental("experimental") || IsExperimental("nodejs_compat") {
		t.Fatal("IsExperimental")
	}
}

func TestInBundle(t *testing.T) {
	files := map[string][]byte{
		"wrangler.jsonc": []byte(`{"name":"app","main":"index.js","compatibility_date":"2026-04-01",
			"compatibility_flags":["nodejs_compat","unsafe_module"]}`),
		"index.js":        []byte(`export default { fetch() { return new Response("ok") } }`),
		"tailworks.jsonc": []byte(`{"tailnet":{"tags":["tag:app"]}}`),
	}
	b, err := bundle.Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	if got := InBundle(b); !slices.Equal(got, []string{"unsafe_module"}) {
		t.Fatalf("InBundle = %v", got)
	}
	if InBundle([]byte("not a bundle")) != nil {
		t.Fatal("InBundle of garbage must be nil")
	}
}

// TestExperimentalRefusedByWorkerd: the pinned workerd, without
// --experimental, refuses every flag in Experimental and accepts the stable
// flags tailworks sets; Probe reports exactly that. A workerd bump that
// stabilises a listed flag fails here (remove it); one that adds an
// experimental flag fails in TestExperimentalMatchesUpstream.
func TestExperimentalRefusedByWorkerd(t *testing.T) {
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	flags := append([]string{"nodejs_compat", "nodejs_als", "no_such_flag_zz"}, Experimental...)
	got, err := Probe(wd, flags)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, Experimental) {
		t.Fatalf("workerd %s refuses as experimental:\n  %v\nthe list says:\n  %v\nonly in workerd: %v\nonly in the list: %v",
			version.WorkerdPin, got, Experimental, only(got, Experimental), only(Experimental, got))
	}
	// Cached: the second call runs no workerd.
	if got2, err := Probe(wd, slices.Clone(flags)); err != nil || !slices.Equal(got2, got) {
		t.Fatalf("cached Probe = %v, %v", got2, err)
	}
	if got, err := Probe(wd, []string{"nodejs_compat"}); err != nil || got != nil {
		t.Fatalf("Probe(stable) = %v, %v", got, err)
	}
	if _, err := Probe(wd, []string{"bad flag"}); err == nil {
		t.Fatal("Probe accepted a bad flag name")
	}
	if _, err := Probe("/no/such/workerd", []string{"unsafe_module"}); err == nil {
		t.Fatal("Probe with no workerd must error")
	}
}

func only(a, b []string) []string {
	var out []string
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

// upstreamCapnp is where the pinned workerd's compatibility-date.capnp
// lives ($TW_WORKERD_CAPNP points at a local copy instead).
const upstreamCapnp = "https://raw.githubusercontent.com/cloudflare/workerd/v%s/src/workerd/io/compatibility-date.capnp"

var (
	capnpComment = regexp.MustCompile(`#[^\n]*`)
	capnpFlag    = regexp.MustCompile(`compatEnableFlag\("([a-z0-9_]+)"\)`)
)

// parseExperimental returns the $experimental flags of a
// compatibility-date.capnp: each field declaration (up to its `;`) that
// carries the annotation, by its compatEnableFlag name.
func parseExperimental(src []byte) []string {
	var out []string
	for _, field := range strings.Split(capnpComment.ReplaceAllString(string(src), ""), ";") {
		if !strings.Contains(field, "$experimental") {
			continue
		}
		if m := capnpFlag.FindStringSubmatch(field); m != nil {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestParseExperimental(t *testing.T) {
	src := `# a comment with $experimental and compatEnableFlag("not_this")
struct CompatibilityFlags {
  stable @0 :Bool
      $compatEnableFlag("stable_one")
      $compatEnableDate("2024-01-01");
  exp @1 :Bool
      $compatEnableFlag("exp_one")
      $compatDisableFlag("no_exp_one")
      $experimental;
  exp2 @2 :Bool $compatEnableFlag("exp_two") $experimental;
}`
	if got := parseExperimental([]byte(src)); !slices.Equal(got, []string{"exp_one", "exp_two"}) {
		t.Fatalf("parseExperimental = %v", got)
	}
}

// TestExperimentalMatchesUpstream: Experimental equals the $experimental
// flags of the pinned workerd's compatibility-date.capnp (fetched from
// GitHub; skipped with -short, or when GitHub can't be asked). It fails after a workerd bump
// until the list is updated, and prints the diff.
func TestExperimentalMatchesUpstream(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	var src []byte
	if p := os.Getenv("TW_WORKERD_CAPNP"); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		src = b
	} else {
		url := fmt.Sprintf(upstreamCapnp, version.WorkerdPin)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		b, err := fetchUpstream(ctx, url, time.Second)
		if errors.Is(err, errUpstreamAway) {
			t.Skip(err)
		}
		if err != nil {
			t.Fatalf("%v (is workerd %s tagged upstream?)", err, version.WorkerdPin)
		}
		src = b
	}
	got := parseExperimental(src)
	if len(got) < 10 {
		t.Fatalf("parsed only %v from compatibility-date.capnp; the file's format may have changed", got)
	}
	if !slices.Equal(got, Experimental) {
		t.Fatalf("Experimental is stale for workerd %s.\nnew upstream (add): %v\nno longer experimental (remove): %v\nupstream's full list:\n  %q",
			version.WorkerdPin, only(got, Experimental), only(Experimental, got), got)
	}
}

// errUpstreamAway: GitHub gave no answer about the file (no network, rate
// limited, an outage, a response cut short), which says nothing about
// Experimental.
var errUpstreamAway = errors.New("upstream not reachable")

// fetchUpstream GETs url, up to 3 times with a growing wait in between when
// it fails for a reason that isn't about the file. The last such failure is
// errUpstreamAway. Any other status than 200 (a 404: no such tag) is an
// error at once.
func fetchUpstream(ctx context.Context, url string, wait time.Duration) ([]byte, error) {
	var last error
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("%w: %v", errUpstreamAway, last)
			case <-time.After(time.Duration(i) * wait):
			}
		}
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			last = err
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			last = fmt.Errorf("GET %s: %s", url, resp.Status)
		case resp.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
		case err != nil:
			last = fmt.Errorf("GET %s: reading the body: %w", url, err)
		default:
			return b, nil
		}
	}
	return nil, fmt.Errorf("%w: %v", errUpstreamAway, last)
}

// TestFetchUpstream (#1193): one rate-limited or cut-off answer from GitHub
// on a shared CI runner must not fail TestExperimentalMatchesUpstream; a
// missing file must.
func TestFetchUpstream(t *testing.T) {
	cut := func(w http.ResponseWriter) { // promises more than it sends
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "par")
	}
	status := func(code int) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code) }
	}
	ok := func(w http.ResponseWriter) { io.WriteString(w, "capnp") }
	for _, c := range []struct {
		name    string
		answers []func(http.ResponseWriter) // the last one repeats
		want    string
		away    bool
		calls   int32
	}{
		{name: "ok", answers: []func(http.ResponseWriter){ok}, want: "capnp", calls: 1},
		{name: "429 then ok", answers: []func(http.ResponseWriter){status(429), ok}, want: "capnp", calls: 2},
		{name: "503, cut off, then ok", answers: []func(http.ResponseWriter){status(503), cut, ok}, want: "capnp", calls: 3},
		{name: "always 429", answers: []func(http.ResponseWriter){status(429)}, away: true, calls: 3},
		{name: "404", answers: []func(http.ResponseWriter){status(404)}, calls: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := int(calls.Add(1))
				c.answers[min(n, len(c.answers))-1](w)
			}))
			defer srv.Close()
			b, err := fetchUpstream(t.Context(), srv.URL, time.Millisecond)
			if string(b) != c.want || (err == nil) != (c.want != "") || errors.Is(err, errUpstreamAway) != c.away {
				t.Fatalf("fetchUpstream = %q, %v (want %q, away %v)", b, err, c.want, c.away)
			}
			if calls.Load() != c.calls {
				t.Fatalf("%d requests, want %d", calls.Load(), c.calls)
			}
		})
	}
	srv := httptest.NewServer(nil)
	srv.Close() // refuses connections: offline
	if _, err := fetchUpstream(t.Context(), srv.URL, time.Millisecond); !errors.Is(err, errUpstreamAway) {
		t.Fatalf("no server: %v, want errUpstreamAway", err)
	}
}
