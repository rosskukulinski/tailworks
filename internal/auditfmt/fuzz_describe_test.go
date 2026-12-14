package auditfmt_test

// Fuzz harness for Describe, which renders an audit record's detail for
// `tw audit` and the admin console (THREAT-MODEL.md B4 → B6: a host's or
// a tenant's detail map, shown to an operator). Both callers escape what
// they print (cmd/tw tsafe, html/template), so the oracles here are
// Describe's own: it never panics on a detail of any shape (its type
// assertions are all checked), it is deterministic, it never emits a Go
// format error (`%!s(…)`) or more than a bounded amount of text, and it
// adds no control, bidi or line-break byte of its own: on a detail whose
// every string is termsafe-clean, the row is one clean line. Plumbing is
// membership in PlumbingKinds.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/auditfmt"
	"github.com/rosskukulinski/tailworks/internal/termsafe"
)

// kinds are every kind Describe renders specially (auditfmt.go), plus one
// of each family it doesn't.
var kinds = []string{
	"approval_decision", "approval_denied", "approval_other", "approval_requested", "approval_timeout",
	"audit_dropped", "create", "credential", "deny", "device_delete", "expose_off", "expose_on",
	"kill", "kv_delete", "kv_put", "mint", "notification_delete", "notification_failed", "notification_put", "notification_test",
	"public_object_created", "public_rejected", "public_request", "ready", "revoke",
	"secret_delete", "secret_put", "secret_release", "spawn", "telemetry_delete", "telemetry_put", "telemetry_release",
	"tenant_note", "upgrade_step", "zzz_unknown",
}

// contains reports whether any string in v (keys and values, recursively)
// contains sub.
func contains(v any, sub string) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, sub)
	case map[string]any:
		for k, e := range x {
			if contains(k, sub) || contains(e, sub) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if contains(e, sub) {
				return true
			}
		}
	}
	return false
}

// clean reports whether every string in v (keys and values, recursively)
// is one termsafe would print unchanged.
func clean(v any) bool {
	switch x := v.(type) {
	case string:
		return termsafe.String(x) == x
	case map[string]any:
		for k, e := range x {
			if !clean(k) || !clean(e) {
				return false
			}
		}
	case []any:
		for _, e := range x {
			if !clean(e) {
				return false
			}
		}
	}
	return true
}

func FuzzDescribe(f *testing.F) {
	f.Add("create", "o1", "alice@example.com", "", `{"namespace":"Room","name":"r1","tags":["tag:room"]}`)
	f.Add("create", "o1", "", "", `{"namespace":1,"name":true,"tags":null}`)
	f.Add("spawn", "o2", "", "", `{"parent":"o1","lim":{"tools":["a"]},"ttl":"10m","tags":["tag:x"]}`)
	f.Add("kill", "o1", "", "", `{"reason":"\u001b[31mred\u001b[0m","requested":"o0","pushed":true}`)
	f.Add("kill", "o1", "bob", "", `{"reason":7,"requested":{"a":1},"pushed":"true"}`)
	f.Add("approval_decision", "", "", "", `{"workload":"w","workflow":"f","instance":"i","step":"s","decision":"approve","comment":"ok","approver":{"user":"bob","via":"ui"}}`)
	f.Add("approval_denied", "", "", "x", `{"approver":"not a map","decision":["a"]}`)
	f.Add("approval_decision", "", "", "", `{"approver":{"user":5,"node":null,"tags":[1]},"decision":null}`)
	f.Add("public_request", "", "", "", `{"method":"GET","path":"/a\nb","status":200,"ip":"1.2.3.4","ms":3}`)
	f.Add("public_rejected", "", "", "", `{"rateLimited":1,"notPublic":2,"badRequest":"x","topIPs":{"1.1.1.1":3},"uniqueIPApprox":7}`)
	f.Add("deny", "o", "", "lease_lost", `{}`)
	f.Add("deny", "o", "", "lease_lost", `{"message":""}`)
	f.Add("deny", "o", "", "", `null`)
	f.Add("weird", "o", "", "", "{\"a\":{\"b\":[1,2,{\"c\":\"\u202e\"}]},\"<\":\"&>\"}")
	f.Add("notification_test", "", "", "", `{"origin":"https://x","delivered":"yes","error":null}`)
	f.Fuzz(func(t *testing.T, kind, objectID, actingFor, code, detail string) {
		var d map[string]any
		if err := json.Unmarshal([]byte(detail), &d); err != nil {
			return
		}
		name := func(id any) string { return "n:" + fmt.Sprint(id) }
		// "%!" in the output is a Go format error only when no input
		// carried it: Describe prints a code or detail of "%!" verbatim.
		pctIn := contains([]any{kind, objectID, actingFor, code}, "%!") || contains(d, "%!")
		cleanIn := clean(kind) && clean(objectID) && clean(actingFor) && clean(code) && clean(d)
		bound := 8*(len(detail)+len(kind)+len(objectID)+len(actingFor)+len(code)) + 512
		for _, k := range append([]string{kind}, kinds...) {
			out := auditfmt.Describe(k, objectID, actingFor, code, d, name)
			if again := auditfmt.Describe(k, objectID, actingFor, code, d, name); again != out {
				t.Fatalf("Describe(%q) is not deterministic: %q then %q", k, out, again)
			}
			if !pctIn && strings.Contains(out, "%!") {
				t.Fatalf("Describe(%q, %s) = %q: a Go format error in an audit row", k, detail, out)
			}
			if len(out) > bound {
				t.Fatalf("Describe(%q) wrote %d bytes from %d bytes of detail", k, len(out), len(detail))
			}
			if cleanIn && (termsafe.String(out) != out || strings.ContainsAny(out, "\r\n")) {
				t.Fatalf("Describe(%q, %s) = %q: a control, bidi or line-break byte of its own", k, detail, out)
			}
			auditfmt.Describe(k, objectID, actingFor, code, d, nil) // nil name: the ID itself
		}
		if got, want := auditfmt.Plumbing(kind), slices.Contains(auditfmt.PlumbingKinds(), kind); got != want {
			t.Fatalf("Plumbing(%q) = %v, PlumbingKinds says %v", kind, got, want)
		}
		pk := auditfmt.PlumbingKinds()
		if !slices.IsSorted(pk) || len(slices.Compact(slices.Clone(pk))) != len(pk) || !slices.Equal(pk, auditfmt.PlumbingKinds()) {
			t.Fatalf("PlumbingKinds = %q: not sorted, unique and stable", pk)
		}
	})
}
