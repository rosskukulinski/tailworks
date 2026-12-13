package main

import (
	"github.com/rosskukulinski/tailworks/internal/mgmtd"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// `tw up --webhook-allow <cidr,...>` (issue #878; ADR-047 §5): the
// networks tenants' notification webhooks may be delivered to although
// mgmt's default policy refuses them: loopback, private (RFC 1918, ULA),
// link-local, CGNAT and reserved ranges, and this machine's own addresses
// (mgmt/webhook_dial.go). It is tw-mgmt's -webhook-allow. Saved in
// tw.json (Config.WebhookAllow) so a restart and the `tw up --yes` that
// `tw upgrade` runs keep it; passed to mgmt in both layouts. A
// control-plane flag: tw up --join refuses it (up_join.go).

func addWebhookAllowFlag(f *flags) *string {
	f.group(upGroupIsolation, "webhook-allow")
	return f.String("webhook-allow", "", "networks (CIDRs or addresses, comma-separated) that tenants' notification webhooks may be delivered to although mgmt refuses them by default: loopback, private (RFC 1918, ULA), link-local, CGNAT and this machine's own addresses; e.g. 192.168.1.0/24 for a notifier on your LAN (docs/approvals.md)")
}

// saveWebhookAllow validates the flag and records it, normalised, in tw.json.
func saveWebhookAllow(c *Config, v string) error {
	ps, err := mgmt.ParseWebhookAllow(v)
	if err != nil {
		return fail("bad_request", "--webhook-allow: "+err.Error()).
			withFix("tw up --webhook-allow 192.168.1.0/24   (CIDRs or addresses, comma-separated)")
	}
	c.WebhookAllow = mgmt.FormatWebhookAllow(ps)
	return nil
}

// webhookAllowMgmtArgs are tw-mgmt's flags for it (--separate-host).
func (c Config) webhookAllowMgmtArgs() []string {
	if c.WebhookAllow == "" {
		return nil
	}
	return []string{"-webhook-allow", c.WebhookAllow}
}

// webhookAllowSingle sets it on the embedded mgmt (single process).
func (c Config) webhookAllowSingle(mo *mgmtd.Options) {
	mo.WebhookAllow, _ = mgmt.ParseWebhookAllow(c.WebhookAllow)
}
