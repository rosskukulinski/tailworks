package publicspec

import (
	"net/url"
	"testing"
)

func TestValidatePatterns(t *testing.T) {
	good := []string{"/*", "/webhooks/*", "/oauth/callback", "/a/b/c", "/mcp"}
	for _, p := range good {
		s := Spec{Routes: []string{p}}
		if err := s.Validate(); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
	bad := []string{"", "webhooks", "/a/*/b", "/a*", "/a/", "//a", "/a/../b", "/a/./b", "/_tw/*", "/_tw", "/_tw/o/X/y", "/a?b", "/a#b", "/a%2fb", "/a b", "/*/x", "*"}
	// Control bytes (#887, I5): a route pattern is printed on the operator's
	// terminal by tw deploy, and no legitimate path has one.
	bad = append(bad, "/a\x1b[2J", "/a\r\nb", "/a\x00", "/a\x7f", "/a\x1f", "/a\x1b[2J/*")
	for _, p := range bad {
		s := Spec{Routes: []string{p}}
		if err := s.Validate(); err == nil {
			t.Errorf("%q: accepted", p)
		}
	}
	if err := (&Spec{}).Validate(); err == nil {
		t.Error("empty routes accepted")
	}
	if err := (&Spec{Routes: []string{"/a"}, Upgrade: []string{"/b"}}).Validate(); err == nil {
		t.Error("upgrade outside routes accepted")
	}
	if err := (&Spec{Routes: []string{"/a"}, Limits: &Limits{RPS: 5000}}).Validate(); err == nil {
		t.Error("rps above ceiling accepted")
	}
	if err := (&Spec{Routes: []string{"/a"}, Limits: &Limits{MaxBodyBytes: -1}}).Validate(); err == nil {
		t.Error("negative limit accepted")
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pat, p string
		want   bool
	}{
		{"/*", "/", true}, {"/*", "/x/y", true},
		{"/webhooks/*", "/webhooks", true}, {"/webhooks/*", "/webhooks/", true}, {"/webhooks/*", "/webhooks/github", true},
		{"/webhooks/*", "/webhooksx", false}, {"/webhooks/*", "/", false},
		{"/oauth/callback", "/oauth/callback", true}, {"/oauth/callback", "/oauth/callback/x", false}, {"/oauth/callback", "/oauth/callback/", false},
	}
	for _, c := range cases {
		if got := Match(c.pat, c.p); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pat, c.p, got, c.want)
		}
	}
}

func TestCanonicalPath(t *testing.T) {
	ok := []string{"/", "/a", "/a/", "/a/b", "/a/b?x=1"}
	for _, s := range ok {
		u, _ := url.Parse(s)
		if _, err := CanonicalPath(u); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := []string{"/a/../b", "/a//b", "/a/./b", "/a%2F..%2Fb", "/a%5cb", "/_tw/o/Room/x", "/_tw", "/x/%2e%2e/y",
		"/x%00", "/x%1b[31m", "/x%0d%0ay", "/x%09", "/x%7F", "/x%1F"}
	for _, s := range bad {
		u, err := url.Parse(s)
		if err != nil {
			continue
		}
		if p, err := CanonicalPath(u); err == nil {
			t.Errorf("%q: accepted as %q", s, p)
		}
	}
	// url.Parse reads a leading "//" as an authority, so give these paths
	// as the server would decode them from the request target (FZ-08).
	for _, s := range []string{"//", "///", "/a//", "//a"} {
		if p, err := CanonicalPath(&url.URL{Path: s}); err == nil {
			t.Errorf("%q: accepted as %q", s, p)
		}
	}
}

func TestClassSpec(t *testing.T) {
	if err := (&ClassSpec{Create: true}).Validate("Room"); err == nil {
		t.Error("create without maxObjects accepted")
	}
	if err := (&ClassSpec{Create: true, MaxObjects: 1001}).Validate("Room"); err == nil {
		t.Error("maxObjects above ceiling accepted")
	}
	if err := (&ClassSpec{MaxObjects: 3}).Validate("Room"); err == nil {
		t.Error("maxObjects without create accepted")
	}
	if err := (&ClassSpec{Create: true, MaxObjects: 10}).Validate("Room"); err != nil {
		t.Error(err)
	}
}

func TestEffective(t *testing.T) {
	var l *Limits
	if l.Effective() != Defaults {
		t.Fatal("nil limits != defaults")
	}
	e := (&Limits{RPS: 5}).Effective()
	if e.RPS != 5 || e.Burst != Defaults.Burst {
		t.Fatalf("%+v", e)
	}
}

// An unset burst is derived from rps: min(ceiling, max(default, ceil(2*rps))).
// It only ever grows, and an explicit burst is kept as written.
func TestEffectiveDerivesBurst(t *testing.T) {
	for _, tc := range []struct {
		in             Limits
		burst, ipBurst int
	}{
		{Limits{RPS: 5}, 100, 20},
		{Limits{RPS: 200}, 400, 20},
		{Limits{RPS: 1000}, 2000, 20},
		{Limits{RPS: 0.6, IPRPS: 0.4}, 100, 20},
		{Limits{IPRPS: 5}, 100, 20},
		{Limits{IPRPS: 50.5}, 100, 101},
		{Limits{IPRPS: 200}, 100, 400},
		{Limits{RPS: 1000, Burst: 10, IPRPS: 200, IPBurst: 3}, 10, 3},
	} {
		e := tc.in.Effective()
		if e.Burst != tc.burst || e.IPBurst != tc.ipBurst {
			t.Errorf("%+v: burst %d ipBurst %d, want %d %d", tc.in, e.Burst, e.IPBurst, tc.burst, tc.ipBurst)
		}
		if e.Burst > Ceilings.Burst || e.IPBurst > Ceilings.IPBurst {
			t.Errorf("%+v: above the ceilings: %+v", tc.in, e)
		}
	}
}
