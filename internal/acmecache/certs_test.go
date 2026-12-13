package acmecache

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestCertsAllowed(t *testing.T) {
	old := hook
	t.Cleanup(func() { hook = old })
	for _, c := range []struct {
		hook bool
		env  string
		want bool
	}{
		{false, "", true}, // production build: never reads the variable
		{false, "0", true},
		{true, "", false}, // test build: opt-in
		{true, "0", false},
		{true, "yes", false},
		{true, "1", true},
	} {
		hook = c.hook
		t.Setenv(CertsEnv, c.env)
		if got := CertsAllowed(); got != c.want {
			t.Errorf("hook=%v %s=%q: CertsAllowed() = %v, want %v", c.hook, CertsEnv, c.env, got, c.want)
		}
		if got := SkipPrefetch(nil); got != !c.want {
			t.Errorf("hook=%v %s=%q: SkipPrefetch = %v", c.hook, CertsEnv, c.env, got)
		}
	}
}

func TestSkipPrefetchLogsOnce(t *testing.T) {
	old := hook
	t.Cleanup(func() { hook = old })
	hook = true
	t.Setenv(CertsEnv, "")
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	for range 3 {
		if !SkipPrefetch(log) {
			t.Fatal("SkipPrefetch = false in a test build without " + CertsEnv)
		}
	}
	// Once per process: another test may have used the Once already.
	if n := strings.Count(buf.String(), "no HTTPS certificate prefetch"); n > 1 {
		t.Errorf("logged %d times, want at most once:\n%s", n, buf.String())
	}
}

type fakeT struct{ skipped string }

func (f *fakeT) Helper()          {}
func (f *fakeT) Skip(args ...any) { f.skipped = fmt.Sprint(args...) }

func TestSkipWithoutCerts(t *testing.T) {
	t.Setenv(CertsEnv, "")
	var f fakeT
	SkipWithoutCerts(&f)
	if !strings.Contains(f.skipped, "letsencrypt.yml") || !strings.Contains(f.skipped, "#1060") {
		t.Errorf("skip message %q should name the weekly workflow and #1060", f.skipped)
	}
	t.Setenv(CertsEnv, "1")
	f = fakeT{}
	SkipWithoutCerts(&f)
	if f.skipped != "" {
		t.Errorf("skipped with %s=1: %q", CertsEnv, f.skipped)
	}
}

func TestCertTailnet(t *testing.T) {
	t.Setenv(CertTailnetEnv, "tail3.ts.net")
	t.Setenv(CertsEnv, "")
	if CertTailnet("tail3.ts.net") {
		t.Error("tailnet 3 allowed without " + CertsEnv + "=1")
	}
	t.Setenv(CertsEnv, "1")
	if !CertTailnet("tail3.ts.net") || CertTailnet("other.ts.net") || CertTailnet("") {
		t.Error("CertTailnet allows only $" + CertTailnetEnv)
	}
	t.Setenv(CertTailnetEnv, "")
	if CertTailnet("") {
		t.Error("an empty tailnet is never allowed")
	}
}
