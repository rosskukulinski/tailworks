package mgmt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRotateFileCustody (issue #971): `tw custody rotate` re-seals every
// entry of file custody (a workload's secrets, a volume key, an object's
// auth key, notification and telemetry settings, a warm key, an OBO root
// key, the shared ID secret) under a new key, after which only the new key
// reads them and a reader holding the old key (a copy of the state
// directory) fails on every one. A dry run writes nothing, an entry no
// name maps to is refused before any key is written, and a run
// interrupted part way leaves both keys and a mix of entries that
// OpenFileCustody refuses and a second run finishes.
func TestRotateFileCustody(t *testing.T) {
	ctx := context.Background()
	w := newTenantWorld(t)
	e := w.e
	tn := w.populate(t, "a.ts.net")
	fc := w.cust.Custody.(*FileCustody)
	dir := fc.dir
	// Through mgmt's indexed custody, as the pool and the OBO issuer write.
	for _, n := range []string{poolCustodyName(tn, "k_warm"), oboCustodyName(tn)} {
		if err := e.m.custody.Put(ctx, n, []byte("value of "+n)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := LoadSharedIDSecret(ctx, filepath.Join(t.TempDir(), "id.secret"), e.store, fc); err != nil {
		t.Fatal(err)
	}
	kid, err := e.store.SecretChoice(ctx, idSecretChoice)
	if err != nil {
		t.Fatal(err)
	}
	known := []string{secretsCustodyName(tn, "support"), secretsCustodyName(tn, "never-deployed"), volumeKeyName(tn, "support"),
		notifyCustodyName(tn), telemetryCustodyName(tn), poolCustodyName(tn, "k_warm"), oboCustodyName(tn), idSecretCustodyName(kid)}
	before := map[string][]byte{}
	for _, n := range known {
		v, err := fc.Get(ctx, n)
		if err != nil {
			t.Fatalf("%s before: %v", n, err)
		}
		before[n] = v
	}
	keyPath := CustodyKeyPath(dir)
	oldKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	files, _, err := fc.files()
	if err != nil {
		t.Fatal(err)
	}
	keyIs := func(want []byte) {
		t.Helper()
		got, err := os.ReadFile(keyPath)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("custody.key changed: %v", err)
		}
	}
	noNewKey := func() {
		t.Helper()
		if _, err := os.Stat(CustodyNewKeyPath(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("custody.key.new: %v", err)
		}
	}
	readsAll := func(c Custody) {
		t.Helper()
		for n, want := range before {
			if got, err := c.Get(ctx, n); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%s: %v", n, err)
			}
		}
	}
	now := e.m.now().UnixMilli()

	// Dry run: every entry mapped, nothing written.
	rep, err := RotateFileCustody(ctx, e.store, dir, now, true)
	if err != nil || rep.Files != len(files) || len(rep.Names) != rep.Files || rep.Resealed != 0 || rep.Rotated || rep.Resumed {
		t.Fatalf("dry run: %+v %v", rep, err)
	}
	for _, n := range known {
		if !containsName(rep.Names, n) {
			t.Errorf("dry run: %s not mapped (%v)", n, rep.Names)
		}
	}
	keyIs(oldKey)
	noNewKey()
	readsAll(fc)

	// An entry nothing names: refused before any key is written.
	orphan := "tw/" + tn + "/o_gone/authkey"
	fc.Put(ctx, orphan, []byte("k-orphan"))
	rep, err = RotateFileCustody(ctx, e.store, dir, now, false)
	if !errors.Is(err, ErrCustodyUnmapped) || len(rep.Unmapped) != 1 || rep.Unmapped[0] != fc.fileName(orphan) || rep.Resealed != 0 {
		t.Fatalf("unmapped: %+v %v", rep, err)
	}
	keyIs(oldKey)
	noNewKey()
	readsAll(fc)
	if err := os.Rename(filepath.Join(fc.SecretsDir(), fc.fileName(orphan)), filepath.Join(t.TempDir(), "orphan")); err != nil {
		t.Fatal(err)
	}

	// Interrupted after two entries: a directory where the third entry's
	// tmp file goes makes its write fail (the loop runs in name order).
	sorted := rep.Names
	stuck := sorted[2]
	if err := os.Mkdir(fc.path(stuck)+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	rep, err = RotateFileCustody(ctx, e.store, dir, now, false)
	if err == nil || !strings.Contains(err.Error(), "reseal "+stuck) || rep.Resealed != 2 || rep.Rotated {
		t.Fatalf("interrupted: %+v %v", rep, err)
	}
	keyIs(oldKey) // the old key is still the key
	if _, err := os.Stat(CustodyNewKeyPath(dir)); err != nil {
		t.Fatalf("custody.key.new after the interruption: %v", err)
	}
	// mgmt refuses to start on the mix.
	if _, err := OpenFileCustody(dir); !errors.Is(err, ErrCustodyRotationIncomplete) || !strings.Contains(err.Error(), "tw custody rotate") {
		t.Fatalf("OpenFileCustody on an interrupted rotation: %v", err)
	}
	// The first two are under the new key, the rest under the old.
	for i, n := range sorted {
		_, err := fc.Get(ctx, n)
		if under := err == nil; under != (i >= 2) {
			t.Errorf("entry %d %s under the old key: %v (err %v)", i, n, under, err)
		}
	}
	if err := os.Remove(fc.path(stuck) + ".tmp"); err != nil {
		t.Fatal(err)
	}

	// Again: it resumes, finishes, and the old key is gone.
	rep, err = RotateFileCustody(ctx, e.store, dir, now, false)
	if err != nil || !rep.Resumed || rep.Present != 2 || rep.Resealed != len(sorted)-2 || rep.Verified != len(sorted) || !rep.Rotated || !rep.Audited || len(rep.Warnings) != 0 {
		t.Fatalf("resumed: %+v %v", rep, err)
	}
	noNewKey()
	newKey, err := os.ReadFile(keyPath)
	if err != nil || bytes.Equal(newKey, oldKey) || len(newKey) != 32 {
		t.Fatalf("custody.key after the rotation: %v", err)
	}
	if st, _ := os.Stat(keyPath); st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", st.Mode())
	}
	// Only the new key reads the entries, all of them, with their values.
	nfc, err := OpenFileCustody(dir)
	if err != nil {
		t.Fatal(err)
	}
	readsAll(nfc)
	for _, n := range sorted {
		if _, err := nfc.Get(ctx, n); err != nil {
			t.Errorf("%s under the new key: %v", n, err)
		}
	}
	// A reader holding the old key (mgmt's open custody; a copy of the
	// state directory from before) fails on every entry: an
	// authentication failure, not a missing entry.
	old, err := newFileCustody(dir, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Custody{fc, old} {
		for _, n := range sorted {
			if _, err := c.Get(ctx, n); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("%s still readable under the old key: %v", n, err)
			}
		}
	}
	// The index still names every tenant entry, and mgmt starts on the
	// rotated custody: the ID secret is where the choice row says.
	idx, _ := e.store.IndexedCustodyNames(ctx)
	for _, n := range known {
		if custodyTenant(n) != "mgmt" && !containsName(idx, n) {
			t.Errorf("%s dropped from custody_names", n)
		}
	}
	if _, err := LoadSharedIDSecret(ctx, filepath.Join(t.TempDir(), "id.secret"), e.store, nfc); err != nil {
		t.Fatal(err)
	}
	// The mgmt chain records the rotation: counts, never a value or a key.
	recs, err := e.store.ListAudit(ctx, AuditFilter{Chain: "mgmt", Kinds: []string{"custody_rotate"}})
	if err != nil || len(recs) != 1 {
		t.Fatalf("custody_rotate records: %d %v", len(recs), err)
	}
	var d struct {
		Entries, Resealed, Present int
		Resumed                    bool
		Custody                    string
	}
	if err := json.Unmarshal(recs[0].Detail, &d); err != nil || d.Entries != len(sorted) || d.Resealed != len(sorted)-2 || d.Present != 2 || !d.Resumed || d.Custody != CustodyFingerprint(nfc) {
		t.Fatalf("custody_rotate detail: %s %v", recs[0].Detail, err)
	}
	for _, v := range before {
		if bytes.Contains(recs[0].Raw, v) {
			t.Fatal("the audit record holds a value")
		}
	}

	// A second rotation starts from a clean state and re-seals everything
	// again; the key the first rotation made is retired in its turn.
	rep, err = RotateFileCustody(ctx, e.store, dir, now, false)
	if err != nil || rep.Resumed || rep.Present != 0 || rep.Resealed != len(sorted) || !rep.Rotated {
		t.Fatalf("second rotation: %+v %v", rep, err)
	}
	if k, _ := os.ReadFile(keyPath); bytes.Equal(k, newKey) {
		t.Fatal("second rotation kept the key")
	}
	for _, n := range sorted {
		if _, err := nfc.Get(ctx, n); err == nil {
			t.Fatalf("%s readable under the retired key", n)
		}
	}
	nfc2, err := OpenFileCustody(dir)
	if err != nil {
		t.Fatal(err)
	}
	readsAll(nfc2)

	// A custody.key.new that isn't a key (a crash while it was being
	// written left it empty): mgmt refuses to start, a dry run says a run
	// would remove it, and the run does, once every entry has read under
	// the old key, then rotates as usual.
	if err := os.WriteFile(CustodyNewKeyPath(dir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFileCustody(dir); !errors.Is(err, ErrCustodyRotationIncomplete) {
		t.Fatalf("OpenFileCustody with an empty custody.key.new: %v", err)
	}
	rep, err = RotateFileCustody(ctx, e.store, dir, now, true)
	if err != nil || rep.Resumed || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "unusable") || !strings.Contains(rep.Warnings[0], "a run removes it") {
		t.Fatalf("dry run with an empty custody.key.new: %+v %v", rep, err)
	}
	if _, err := os.Stat(CustodyNewKeyPath(dir)); err != nil {
		t.Fatalf("the dry run removed custody.key.new: %v", err)
	}
	rep, err = RotateFileCustody(ctx, e.store, dir, now, false)
	if err != nil || rep.Resumed || !rep.Rotated || rep.Resealed != len(sorted) || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "removed") {
		t.Fatalf("run with an empty custody.key.new: %+v %v", rep, err)
	}
	noNewKey()
	nfc3, err := OpenFileCustody(dir)
	if err != nil {
		t.Fatal(err)
	}
	readsAll(nfc3)

	// The same, but an entry is sealed under a key that is neither the
	// current one nor readable from custody.key.new (the interrupted run's
	// key, damaged since): refused, pointing at a backup, nothing removed.
	other := make([]byte, 32)
	for i := range other {
		other[i] = byte(i)
	}
	ofc, err := newFileCustody(dir, other)
	if err != nil {
		t.Fatal(err)
	}
	if err := ofc.Put(ctx, sorted[0], before[sorted[0]]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CustodyNewKeyPath(dir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err = RotateFileCustody(ctx, e.store, dir, now, false)
	if err == nil || !strings.Contains(err.Error(), "restore the custody directory from a backup") || rep.Rotated {
		t.Fatalf("entry under an unknown key beside a damaged custody.key.new: %+v %v", rep, err)
	}
	if _, err := os.Stat(CustodyNewKeyPath(dir)); err != nil {
		t.Fatalf("custody.key.new removed although an entry may be under it: %v", err)
	}
}
