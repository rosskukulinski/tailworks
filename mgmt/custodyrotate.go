package mgmt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Rotating the file custody key (issue #971, `tw custody rotate`).
//
// File custody seals every entry under one AES-256-GCM key, custody.key.
// Whoever copies mgmt's state directory holds that key, and with it reads
// every entry sealed under it, now and later, for as long as the key stays
// in use. Rotation makes such a copy worthless for everything sealed from
// then on: every entry is re-sealed under a new key and the old key is
// retired. The entries' values don't change (a value the copy already
// decrypted has to be changed by hand; docs/secrets.md "Rotating the
// custody key"). Setec custody has no key here to rotate: setec seals its
// own store.
//
// Run with mgmt stopped, like the migration (custodymigrate.go). A
// FileCustody binds its key when it is opened (OpenFileCustody), so a
// running mgmt would keep sealing new entries under the retired key and
// fail to read the ones already re-sealed. The sealed format carries no
// key ID, so there is no online path; `tw custody rotate` refuses while
// tailworks runs.
//
// Atomicity. The new key is written beside the old one as custody.key.new.
// Every entry is re-sealed in place (a tmp file and a rename each, as Put
// writes), every entry is read back under the new key and synced, and
// then custody.key.new is renamed over custody.key: that one rename
// retires the old key. A run interrupted anywhere before it leaves both
// key files and entries under each key; GCM authentication tells which
// key an entry is under, so running the command again finishes the job
// (Present counts the entries the first run already re-sealed), while
// OpenFileCustody refuses a custody that has custody.key.new in it
// (ErrCustodyRotationIncomplete), so mgmt never starts on the mix, and
// `tw doctor` reports it (custody_key).
//
// An entry can only be re-sealed under its name (the name is the sealed
// data's additional data), so the entries are mapped to their names the
// way the migration maps them (custodyCandidates, BackfillCustodyIndex),
// and a file no name maps to is refused the same way (ErrCustodyUnmapped)
// before any key is written.

// ErrCustodyRotationIncomplete: custody.key.new is next to custody.key, so
// a `tw custody rotate` was interrupted and some entries are sealed under
// each key. Running it again finishes the rotation.
var ErrCustodyRotationIncomplete = errors.New("custody: a key rotation was interrupted")

// CustodyKeyPath is the file custody key of the custody in dir.
func CustodyKeyPath(dir string) string { return filepath.Join(dir, "custody.key") }

// CustodyNewKeyPath is where a rotation keeps the new key until every
// entry is sealed under it.
func CustodyNewKeyPath(dir string) string { return filepath.Join(dir, "custody.key.new") }

// CustodyRotation is what RotateFileCustody did (or, with DryRun, would
// do). It never holds a value or a key.
type CustodyRotation struct {
	Custody string `json:"custody"` // CustodyFingerprint
	DryRun  bool   `json:"dryRun"`
	// Resumed: custody.key.new was already there, left by an interrupted
	// run, and this run finished it.
	Resumed bool `json:"resumed"`
	// Files is how many entries file custody holds.
	Files int `json:"files"`
	// Names are the entries' names, sorted.
	Names []string `json:"names"`
	// Backfilled are the names added to custody_names (with DryRun: the
	// names that would be).
	Backfilled []string `json:"backfilled"`
	// Unmapped are the files no name maps to (under custody/secrets).
	Unmapped []string `json:"unmapped,omitempty"`
	// Partial are leftover *.tmp files of interrupted writes. The write
	// never completed, so they are not entries and are not re-sealed.
	Partial []string `json:"partial,omitempty"`
	// Resealed were under the old key and are now under the new one;
	// Present were under the new key already (an interrupted run).
	Resealed int `json:"resealed"`
	Present  int `json:"present"`
	// Verified were read back under the new key and match.
	Verified int `json:"verified"`
	// Rotated: custody.key is the new key and the old one is gone.
	Rotated bool `json:"rotated"`
	// Audited: the mgmt audit chain has this rotation's custody_rotate
	// record (counts only).
	Audited bool `json:"audited"`
	// Warnings are what went wrong without stopping the rotation.
	Warnings []string `json:"warnings,omitempty"`
}

// eitherCustody reads an entry under the new key first, then the old
// one: what a resumed rotation sees. It only reads (the backfill only
// reads); a write would have to pick a key.
type eitherCustody struct {
	first, second *FileCustody
}

func (c *eitherCustody) Get(ctx context.Context, name string) ([]byte, error) {
	v, err := c.first.Get(ctx, name)
	if err == nil || errors.Is(err, ErrNotFound) {
		return v, err
	}
	return c.second.Get(ctx, name)
}

func (c *eitherCustody) Put(context.Context, string, []byte) error {
	return errors.New("custody: read-only while a rotation maps its entries")
}

func (c *eitherCustody) Delete(context.Context, string) error {
	return errors.New("custody: read-only while a rotation maps its entries")
}

// RotateFileCustody re-seals every entry of the file custody in dir under
// a new key and retires the old one. It first backfills custody_names,
// then maps every file back to its name and refuses (ErrCustodyUnmapped)
// if any is left over, before writing anything. With dryRun it stops
// there. A run that finds custody.key.new resumes the interrupted
// rotation that left it. Run it with mgmt stopped.
func RotateFileCustody(ctx context.Context, st Store, dir string, now int64, dryRun bool) (CustodyRotation, error) {
	rep := CustodyRotation{DryRun: dryRun, Names: []string{}, Backfilled: []string{}}
	s, err := asCustodyIndexStore(st)
	if err != nil {
		return rep, err
	}
	keyPath, newPath := CustodyKeyPath(dir), CustodyNewKeyPath(dir)
	oldKey, err := readCustodyKey(keyPath)
	if err != nil {
		return rep, err
	}
	old, err := newFileCustody(dir, oldKey)
	if err != nil {
		return rep, err
	}
	rep.Custody = CustodyFingerprint(old)
	// cur seals under the new key, once there is one. A custody.key.new
	// that isn't a usable key (a crash while it was being written, a mode
	// someone changed) is removed only once every entry has proved to be
	// under the old key, so nothing sealed under it can be lost.
	var cur *FileCustody
	var unusable error
	switch newKey, err := readCustodyKey(newPath); {
	case err == nil:
		if cur, err = newFileCustody(dir, newKey); err != nil {
			return rep, err
		}
		rep.Resumed = true
	case errors.Is(err, os.ErrNotExist):
	default:
		unusable = err
	}
	// maybeUnderUnusable explains a read failure when the unusable file
	// may be the key the entry is under.
	maybeUnderUnusable := func(err error) error {
		if unusable == nil {
			return err
		}
		return fmt.Errorf("%w; %s is unusable (%v) and may be the key it is sealed under: fix that file, or restore the custody directory from a backup", err, newPath, unusable)
	}
	reader := Custody(old)
	if cur != nil {
		reader = &eitherCustody{first: cur, second: old}
	}
	if rep.Backfilled, err = BackfillCustodyIndex(ctx, st, reader, now, dryRun); err != nil {
		return rep, maybeUnderUnusable(fmt.Errorf("backfill custody_names: %w", err))
	}
	if rep.Backfilled == nil {
		rep.Backfilled = []string{}
	}
	all, _, err := custodyCandidates(ctx, s)
	if err != nil {
		return rep, err
	}
	byFile := make(map[string]string, len(all))
	for _, n := range all {
		byFile[old.fileName(n)] = n
	}
	files, partial, err := old.files()
	if err != nil {
		return rep, err
	}
	rep.Files, rep.Partial = len(files), partial
	values := map[string][]byte{}
	defer func() {
		for _, v := range values {
			clear(v)
		}
	}()
	var todo []string
	for _, f := range files {
		n, ok := byFile[f]
		if !ok {
			rep.Unmapped = append(rep.Unmapped, f)
			continue
		}
		v, err := old.Get(ctx, n)
		switch {
		case err == nil:
			values[n] = v
			todo = append(todo, n)
		case cur != nil:
			// The interrupted run re-sealed it already?
			if v, err2 := cur.Get(ctx, n); err2 == nil {
				values[n] = v
				rep.Present++
			} else {
				return rep, fmt.Errorf("custody entry %s: %w", n, err)
			}
		default:
			return rep, maybeUnderUnusable(fmt.Errorf("custody entry %s: %w", n, err))
		}
		rep.Names = append(rep.Names, n)
	}
	sort.Strings(rep.Names)
	sort.Strings(todo)
	if len(rep.Unmapped) > 0 {
		return rep, fmt.Errorf("%w: %d of %d files in %s", ErrCustodyUnmapped, len(rep.Unmapped), len(files), old.SecretsDir())
	}
	if unusable != nil {
		// Every entry read under the old key: nothing is sealed under
		// the unusable file, so it only blocks mgmt from starting.
		msg := fmt.Sprintf("%s was unusable (%v) and no entry is sealed under it", newPath, unusable)
		if dryRun {
			rep.Warnings = append(rep.Warnings, msg+"; a run removes it")
		} else {
			if err := os.Remove(newPath); err != nil {
				return rep, err
			}
			rep.Warnings = append(rep.Warnings, msg+"; removed")
		}
	}
	if dryRun {
		return rep, nil
	}
	if cur == nil {
		if err := writeCustodyKey(newPath); err != nil {
			return rep, err
		}
		newKey, err := readCustodyKey(newPath)
		if err != nil {
			return rep, err
		}
		if cur, err = newFileCustody(dir, newKey); err != nil {
			return rep, err
		}
	}
	for _, n := range todo {
		if err := cur.Put(ctx, n, values[n]); err != nil {
			return rep, fmt.Errorf("reseal %s: %w", n, err)
		}
		rep.Resealed++
	}
	// Every entry reads back under the new key, and is on disk, before
	// the old key goes.
	for _, n := range rep.Names {
		got, err := cur.Get(ctx, n)
		if err != nil {
			return rep, fmt.Errorf("verify %s: %w", n, err)
		}
		if !bytes.Equal(got, values[n]) {
			return rep, fmt.Errorf("verify %s: the value read back differs", n)
		}
		if err := syncFile(cur.path(n)); err != nil {
			return rep, fmt.Errorf("sync %s: %w", n, err)
		}
		rep.Verified++
	}
	syncDir(cur.SecretsDir())
	if err := os.Rename(newPath, keyPath); err != nil {
		return rep, fmt.Errorf("retire the old key: %w", err)
	}
	syncDir(dir)
	rep.Rotated = true
	detail, _ := json.Marshal(map[string]any{"custody": rep.Custody, "entries": len(rep.Names), "resealed": rep.Resealed, "present": rep.Present, "resumed": rep.Resumed})
	if _, err := st.AppendAudit(ctx, AuditRecord{Chain: "mgmt", TS: time.UnixMilli(now).UTC().Format(time.RFC3339Nano), Kind: "custody_rotate", Detail: detail}); err != nil {
		rep.Warnings = append(rep.Warnings, "the custody_rotate audit record was not written: "+err.Error())
	} else {
		rep.Audited = true
	}
	return rep, nil
}

// syncFile makes p's bytes durable: the old key goes only once every
// re-sealed entry is on disk.
func syncFile(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	err = f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// syncDir makes the renames in dir durable, where the filesystem lets a
// directory be synced (best effort).
func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil {
		f.Sync()
		f.Close()
	}
}
