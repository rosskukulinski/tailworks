package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/mgmtd"
)

// TestUpWebhookAllow (#878): tw up --webhook-allow is validated and saved
// normalised in tw.json, kept by a later tw up (a restart, or tw upgrade's
// tw up --yes) unless given again, and reaches mgmt in both layouts; none
// by default, including for state written before it existed.
func TestUpWebhookAllow(t *testing.T) {
	var old Config
	var mo mgmtd.Options
	old.webhookAllowSingle(&mo)
	if old.webhookAllowMgmtArgs() != nil || mo.WebhookAllow != nil {
		t.Fatalf("old state: %v %v", old.webhookAllowMgmtArgs(), mo.WebhookAllow)
	}
	if fs := upFlagSet(t); fs.Lookup("webhook-allow").Value.String() != "" {
		t.Fatalf("default --webhook-allow = %q", fs.Lookup("webhook-allow").Value.String())
	}

	var c Config
	for _, bad := range []string{"lan", "192.168.1.0/24,x", "10.0.0.0/33"} {
		if err := saveWebhookAllow(&c, bad); err == nil || cliCode(err) != "bad_request" || !strings.Contains(err.Error(), "is not a CIDR") {
			t.Errorf("--webhook-allow %q: %v", bad, err)
		}
	}
	if err := saveWebhookAllow(&c, " 192.168.1.0/24, 10.0.0.7 "); err != nil || c.WebhookAllow != "192.168.1.0/24,10.0.0.7/32" {
		t.Fatalf("saved: %q %v", c.WebhookAllow, err)
	}
	if a := c.webhookAllowMgmtArgs(); !slices.Equal(a, []string{"-webhook-allow", "192.168.1.0/24,10.0.0.7/32"}) {
		t.Fatalf("mgmt args: %v", a)
	}
	c.webhookAllowSingle(&mo)
	if len(mo.WebhookAllow) != 2 || mo.WebhookAllow[0].String() != "192.168.1.0/24" || mo.WebhookAllow[1].String() != "10.0.0.7/32" {
		t.Fatalf("single process: %v", mo.WebhookAllow)
	}

	// A later tw up keeps it; given again, the flag wins (also when empty).
	fs := upFlagSet(t)
	keepSavedUpFlags(fs, c)
	if got := fs.Lookup("webhook-allow").Value.String(); got != "192.168.1.0/24,10.0.0.7/32" {
		t.Fatalf("--webhook-allow = %q, want the saved list", got)
	}
	fs = upFlagSet(t)
	if err := fs.Parse([]string{"--webhook-allow="}); err != nil {
		t.Fatal(err)
	}
	keepSavedUpFlags(fs, c)
	if got := fs.Lookup("webhook-allow").Value.String(); got != "" {
		t.Fatalf("--webhook-allow = %q, want the given empty list", got)
	}
	if err := saveWebhookAllow(&c, ""); err != nil || c.WebhookAllow != "" {
		t.Fatalf("cleared: %q %v", c.WebhookAllow, err)
	}
	if !slices.Contains(upJoinControlFlags, "webhook-allow") {
		t.Error("--webhook-allow is a control-plane flag: tw up --join must refuse it")
	}
}
