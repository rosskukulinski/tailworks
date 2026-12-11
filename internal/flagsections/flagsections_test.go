package flagsections

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestSections(t *testing.T) {
	fs := flag.NewFlagSet("tw-x", flag.ContinueOnError)
	var out bytes.Buffer
	fs.SetOutput(&out)
	s := New(fs)
	fs.String("top", "", "before any section")
	s.Section("Identity")
	fs.String("zeta", "", "z flag")
	fs.String("alpha", "", "a flag")
	s.Section("Empty")
	s.Section("Development and test")
	fs.Bool("local-dev", false, "dev flag")
	fs.String("old", "", "deprecated")
	s.Hide("old")
	fs.Usage()
	got := out.String()
	want := []string{"Usage of tw-x:", "-top", "\nIdentity:\n", "-alpha", "-zeta", "\nDevelopment and test:\n", "-local-dev"}
	at := 0
	for _, w := range want {
		i := strings.Index(got[at:], w)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", w, got)
		}
		at += i + len(w)
	}
	if strings.Contains(got, "Empty") || strings.Contains(got, "-old") {
		t.Errorf("empty section or hidden flag listed:\n%s", got)
	}
	if err := fs.Parse([]string{"-old", "x"}); err != nil {
		t.Errorf("hidden flag must still parse: %v", err)
	}
}
