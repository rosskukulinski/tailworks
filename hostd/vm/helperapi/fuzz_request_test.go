package helperapi_test

// Fuzz harnesses for the hostd → tw-vmhelper wire (security/LOOP.md
// invariant I8: the root helper validates every field of every message
// from the less-trusted hostd and fails one session, never the process;
// issue #940). This file runs on any OS: the request decode and the
// protocol-range check both sides apply at upgrade (ADR-041 §2). The
// SCM_RIGHTS parser is in fuzz_rights_test.go, the packet reader in
// fuzz_readrequest_linux_test.go, and the helper's per-op field checks in
// hostd/vm/helper/fuzz_validate_linux_test.go.

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// FuzzRequestDecode: any packet decodes into a Request without panic; a
// request that decodes re-encodes to a fixed point (the helper echoes
// fields from it in its log and answers); Volume.String does not depend
// on the key (the key must never reach a log line).
func FuzzRequestDecode(f *testing.F) {
	for _, s := range []string{
		`{"op":"ping"}`,
		`{"op":"start","start":{"name":"vm","memMiB":256,"vcpus":1,"bootArgs":"console=ttyS0","mtu":1500,"guestMAC":"06:00:ac:10:00:02","guestCID":3,"vsockPort":1024,"volume":{"name":"t/w","epoch":1,"key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","format":true}}}`,
		`{"op":"attach","attach":{"name":"t/w","epoch":2,"key":"AA=="}}`,
		`{"op":"snapshot-base","snapshot":{"of":"tw-3"}}`,
		`{"op":"cpu","cpuQuotaUs":50000}`,
		`{"op":"start","start":{"restore":"tw-base1","volumeSlot":true,"base":true}}`,
		`{"op":"start","start":{"image":true,"scratchMiB":512,"pids":100,"hugePages":"auto"}}`,
		`{"op":"start","start":{"volume":{"key":"not base64"}}}`,
		`{"op":"start","start":{"volume":{"key":"dm9sdW1le3ZvbHVtZXs=","name":"volume{"}}}`,
		`{}`, `null`, `[]`, ``, `{"op":"start","start":null}`, `{"op":"kill","op":"ping"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, pkt []byte) {
		var r helperapi.Request
		if json.Unmarshal(pkt, &r) != nil {
			return
		}
		b1, err := json.Marshal(r)
		if err != nil {
			t.Fatalf("a decoded Request does not re-encode: %v (%s)", err, pkt)
		}
		var r2 helperapi.Request
		if err := json.Unmarshal(b1, &r2); err != nil {
			t.Fatalf("hostd's own encoding does not decode: %v (%s)", err, b1)
		}
		if b2, err := json.Marshal(r2); err != nil || !bytes.Equal(b1, b2) {
			t.Fatalf("encode∘decode is not a fixed point (%v):\n%s\n%s", err, b1, b2)
		}
		vols := []*helperapi.Volume{r.Attach}
		if r.Start != nil {
			vols = append(vols, r.Start.Volume)
		}
		for _, v := range vols {
			if v == nil || len(v.Key) == 0 {
				continue
			}
			other := *v
			other.Key = bytes.Repeat([]byte{0xa5}, len(v.Key))
			if v.String() != other.String() {
				t.Fatalf("Volume.String depends on the key: %q vs %q", v.String(), other.String())
			}
		}
	})
}

// FuzzCompatible: Check and Compatible agree on every advertised range; a
// peer that speaks our Version is compatible whatever else it speaks; a
// well-formed range entirely below MinVersion or above Version is not; a
// peer that advertises no minimum (a helper from before ranges) is read as
// speaking its maximum alone.
func FuzzCompatible(f *testing.F) {
	f.Add(0, helperapi.Version)
	f.Add(helperapi.MinVersion, helperapi.Version)
	f.Add(1, 1)
	f.Add(helperapi.Version+1, helperapi.Version+5)
	f.Add(-1, 2)
	f.Add(5, 2)
	f.Add(0, 0)
	f.Add(math.MinInt, math.MaxInt)
	f.Fuzz(func(t *testing.T, peerMin, peerMax int) {
		got := helperapi.Compatible(peerMin, peerMax)
		err := helperapi.Check(helperapi.Response{MinVersion: peerMin, Version: peerMax})
		if (err == nil) != got {
			t.Fatalf("Check %v but Compatible %v for [%d, %d]", err, got, peerMin, peerMax)
		}
		lo := peerMin
		if lo <= 0 || lo > peerMax {
			lo = peerMax // no (or an inverted) minimum: the peer speaks peerMax alone
		}
		switch {
		case lo <= helperapi.Version && peerMax >= helperapi.Version && !got:
			t.Fatalf("a peer speaking our version %d ([%d, %d]) is refused", helperapi.Version, peerMin, peerMax)
		case (peerMax < helperapi.MinVersion || lo > helperapi.Version) && got:
			t.Fatalf("a peer speaking only [%d, %d] is accepted by [%d, %d]", lo, peerMax, helperapi.MinVersion, helperapi.Version)
		}
	})
}
