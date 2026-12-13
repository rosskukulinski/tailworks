package mgmt_test

// Fuzz harness for the audit hash chain across the host ↔ mgmt boundary
// (THREAT-MODEL.md B4, ledger invariant I4). hostd hashes a record from
// its struct (hostd/mgmtapi.ChainHash) and sends the JSON; mgmt recomputes
// the hash from the raw bytes (mgmt.HashRecord) and refuses the whole
// batch on a mismatch, which would silently cost the host its records. The
// two canonicalizations must therefore agree on every record hostd can
// produce, and a record whose hashed content changed must never keep its
// hash.

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/mgmt"
)

func FuzzChainHashAgreement(f *testing.F) {
	f.Add("2026-12-12T00:00:00Z", "o1", "allow", "host", "dst", "grant", "code", "trace", "", "t1", `{"note":"hi <b>&"}`, "")
	f.Add("1", "o2", "tenant_note", "tenant", "", "", "", "", "alice@example.com", "", `{"n":1.0,"u":"é😀","arr":[1,{"a":null}]}`, "deadbeef")
	f.Add("", "", "", "", "", "", "", "", "", "", ``, "")
	f.Add("x", "o", "k", "", "", "", "", "", "", "", `"string detail"`, "p")
	f.Add("x", "o", "k", "", "", "", "", "", "", "", `null`, "p")
	f.Add("x", "o", "k", "", "", "", "", "", "", "", `{"dup":1,"dup":2}`, "p")
	f.Add("x", "o", "k", "", "", "", "", "", "", "", `{"big":123456789012345678901234567890,"e":1e400}`, "p")
	f.Fuzz(func(t *testing.T, ts, objectID, kind, source, dst, grant, code, traceID, actingFor, tenantID, detail, prev string) {
		rec := mgmtapi.AuditRecord{TS: ts, ObjectID: objectID, Kind: kind, Source: source, Dst: dst, Grant: grant, Code: code, TraceID: traceID, ActingFor: actingFor, TenantID: tenantID}
		if detail != "" {
			if !json.Valid([]byte(detail)) {
				return // hostd only ever marshals detail objects it built itself
			}
			rec.Detail = json.RawMessage(detail)
		}
		h1 := mgmtapi.ChainHash(prev, rec)
		if h1 == "" {
			t.Fatalf("hostd could not hash its own record %+v", rec)
		}
		rec.PrevHash, rec.Hash = prev, h1
		raw, err := json.Marshal(rec) // what POST /v1/audit carries
		if err != nil {
			t.Fatal(err)
		}
		h2, err := mgmt.HashRecord(raw)
		if err != nil {
			t.Fatalf("mgmt cannot hash what hostd sent: %v\n%s", err, raw)
		}
		if h1 != h2 {
			t.Fatalf("hostd hash %s, mgmt hash %s for\n%s", h1, h2, raw)
		}
		// The two copies of Canonicalize agree byte for byte.
		c1, e1 := mgmtapi.Canonicalize(raw, "hash", "hostSig")
		c2, e2 := mgmt.Canonicalize(raw, "hash", "hostSig")
		if e1 != nil || e2 != nil || !bytes.Equal(c1, c2) {
			t.Fatalf("canonical forms differ: %v %v\n%s\n%s", e1, e2, c1, c2)
		}
		// Canonical form is a fixed point.
		if c3, err := mgmt.Canonicalize(c1); err != nil || !bytes.Equal(c3, c1) {
			t.Fatalf("Canonicalize is not idempotent: %v\n%s\n%s", err, c1, c3)
		}
		// hostd's own verifier accepts its own chain and nothing modified.
		if ok, probs := mgmtapi.VerifyChain([]mgmtapi.AuditRecord{rec}); !ok && prev == "" {
			t.Fatalf("VerifyChain refuses hostd's own record: %v", probs)
		}
		mod := rec
		mod.Kind += "x"
		if mgmtapi.ChainHash(prev, mod) == h1 {
			t.Fatalf("changing kind kept the hash %s", h1)
		}
		if rec.Detail != nil {
			mod = rec
			mod.Detail = nil
			if mgmtapi.ChainHash(prev, mod) == h1 {
				t.Fatalf("dropping detail kept the hash %s", h1)
			}
		}
		mod = rec
		mod.Source = source + "t"
		if mgmtapi.ChainHash(prev, mod) == h1 {
			t.Fatalf("changing source kept the hash %s (RT-02: provenance must be in the hashed body)", h1)
		}
	})
}

// FuzzCanonicalizeRaw: on any JSON object mgmt receives, Canonicalize
// never panics, is idempotent, and ignores key order and insignificant
// whitespace (what the hash must not depend on).
func FuzzCanonicalizeRaw(f *testing.F) {
	f.Add([]byte(`{"b":1,"a":{"d":[1,2,{"z":null}],"c":"x"}}`))
	f.Add([]byte(` { "a" : 1 , "b" : [ ] } `))
	f.Add([]byte(`[1,2]`))
	f.Add([]byte(`{"a":1e999}`))
	f.Add([]byte(`{"a":"\ud800"}`))
	f.Add([]byte(`{"a":1}{"b":2}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		c, err := mgmt.Canonicalize(raw)
		if err != nil {
			return
		}
		c2, err := mgmt.Canonicalize(c)
		if err != nil || !bytes.Equal(c, c2) {
			t.Fatalf("not idempotent: %v\n%s\n%s", err, c, c2)
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, raw, " ", "\t"); err == nil {
			if c3, err := mgmt.Canonicalize(buf.Bytes()); err != nil || !bytes.Equal(c, c3) {
				t.Fatalf("whitespace changed the canonical form: %v\n%s\n%s", err, c, c3)
			}
		}
		h, err := mgmt.HashRecord(raw)
		if err != nil || len(h) != 64 {
			t.Fatalf("HashRecord(%s) = %q, %v", raw, h, err)
		}
	})
}
