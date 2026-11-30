package auditfmt

import (
	"fmt"
	"sort"
	"strings"
)

// plumbingKinds are the audit kinds `tw audit` and the console's audit page
// hide by default (#406): records of keys, credentials and configuration
// released to a host, pool and container bookkeeping, and the steps of
// upgrades and purges. Each still records access to key material or a
// host-side change, so the audit log and GET /v1/audit keep every one; only
// the default view leaves them out. `tw audit --all` or `--kind`, and the
// console's "show plumbing" link or event filter, show them.
// One kind per line, sorted.
var plumbingKinds = map[string]bool{
	"container_release": true,
	"container_reserve": true,
	"credential":        true,
	"image_pin":         true,
	"obo_root":          true,
	"release_artifact":  true,
	"remint":            true,
	"revoke":            true,
	"secret_release":    true,
	"telemetry_release": true,
	"tenant_purge_host": true,
	"transfer":          true,
	"upgrade_step":      true,
	"volume_key":        true,
}

// Plumbing reports whether kind is hidden from the default audit view.
func Plumbing(kind string) bool { return plumbingKinds[kind] }

// PlumbingKinds lists the hidden kinds, sorted.
func PlumbingKinds() []string {
	out := make([]string, 0, len(plumbingKinds))
	for k := range plumbingKinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// HiddenSummary renders counts of hidden kinds as "N plumbing records
// hidden (kind ×n, …)"; "" when nothing was hidden.
func HiddenSummary(counts map[string]int) string {
	n := 0
	ks := make([]string, 0, len(counts))
	for k, c := range counts {
		n += c
		ks = append(ks, k)
	}
	if n == 0 {
		return ""
	}
	sort.Strings(ks)
	parts := make([]string, len(ks))
	for i, k := range ks {
		parts[i] = fmt.Sprintf("%s ×%d", k, counts[k])
	}
	word := "records"
	if n == 1 {
		word = "record"
	}
	return fmt.Sprintf("%d plumbing %s hidden (%s)", n, word, strings.Join(parts, ", "))
}
