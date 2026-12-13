package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw custody rotate (issue #971; docs/secrets.md "Rotating the custody
// key"): re-seal every file custody entry of a tw up install under a new
// custody key and retire the old one, so a copy of the state directory (a
// leaked backup, a host that could read mgmt's files) stops decrypting
// what is sealed from then on. The values don't change: a secret the copy
// could already read has to be changed by hand. Run with tailworks
// stopped, like tw custody migrate: mgmt binds the key when it opens
// custody, so a running mgmt would seal under the retired key. Setec
// custody has no key here to rotate; the command says so and exits 0.

// custodyRotateCmd is the exact command for the install in dir: what
// already_running and tw doctor print. --state-dir is named unless dir is
// the default.
func custodyRotateCmd(dir string) string {
	cmd := "tw custody rotate"
	if !isDefaultStateDir(dir, "") && os.Getenv("TW_STATE_DIR") == "" { // up_defaults.go
		cmd += " --state-dir " + dir
	}
	return cmd
}

type custodyRotateResult struct {
	mgmt.CustodyRotation
	// Message says why nothing was rotated, when nothing was: setec
	// custody seals its own store and holds its own key.
	Message string `json:"message,omitempty"`
}

func cmdCustodyRotate(f *flags, dryRun bool, setecURL, to string) error {
	if setecURL != "" || to != "" {
		return fail("bad_request", "tw custody rotate takes neither --setec-url nor --to: it rotates this install's file custody key in place", "usage: tw "+custodyUsage)
	}
	s, err := openState(*f.stateDir)
	if err != nil {
		return err
	}
	if !s.configured() {
		if s.Link != nil {
			return fail("remote_unsupported", "tw custody runs on the host that runs tw up (this machine is linked to "+s.Link.Endpoint+")")
		}
		return fail("not_up", "tw is not set up in "+s.Dir).withFix("tw up")
	}
	if s.Cfg.joined() {
		return errJoinedCustody(s, "tw custody rotate") // custody_joined.go
	}
	if s.Cfg.Custody == "setec" {
		res := custodyRotateResult{
			CustodyRotation: mgmt.CustodyRotation{Custody: mgmt.CustodyFingerprint(&mgmt.SetecCustody{BaseURL: s.Cfg.SetecURL}), DryRun: dryRun, Names: []string{}, Backfilled: []string{}},
			Message:         "this install keeps its secrets in setec custody: no custody key on this machine; setec seals its own store and manages that key, so rotate it there",
		}
		emit(f, res, func() {
			fmt.Printf("✓ custody  setec (%s): no custody key on this machine, nothing to rotate\n", s.Cfg.SetecURL)
			fmt.Println("  setec seals its own store and manages that key; rotate it there")
		})
		return nil
	}
	if _, act := serviceOf(s); act || s.supervisorAlive() {
		return fail("already_running", "tailworks is running from "+s.Dir+"; rotating the custody key needs it stopped: mgmt seals with the key it opened, so a secret written during the rotation would be sealed under the retired key").
			withFix("tw down", custodyRotateCmd(s.Dir), "tw up")
	}
	dir := filepath.Join(s.Dir, "mgmt", "custody")
	if _, err := os.Stat(mgmt.CustodyKeyPath(dir)); errors.Is(err, os.ErrNotExist) {
		return fail("bad_request", "no file custody in "+dir+" yet: tw-mgmt creates its key on its first start; nothing to rotate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	dsn, err := s.Cfg.storeDSN(s.Dir)
	if err != nil {
		return err
	}
	st, err := mgmt.OpenStore(ctx, dsn)
	if err != nil {
		return fail("bad_request", "mgmt's store: "+err.Error())
	}
	defer st.Close()
	rep, err := mgmt.RotateFileCustody(ctx, st, dir, time.Now().UnixMilli(), dryRun)
	res := custodyRotateResult{CustodyRotation: rep}
	secrets := filepath.Join(dir, "secrets")
	switch {
	case errors.Is(err, mgmt.ErrCustodyUnmapped):
		lines := []string{"no store row and no custody_names entry names these files in " + secrets + ", so nothing in tailworks reads them:"}
		for _, n := range rep.Unmapped {
			lines = append(lines, "  "+n)
		}
		lines = append(lines, "they are left by a write that was interrupted, or by data deleted before custody names were indexed")
		return fail("custody_unmapped", fmt.Sprintf("%d of %d custody entries map to no name; nothing was re-sealed", len(rep.Unmapped), rep.Files), lines...).
			withFix("move them out of " + secrets + " (e.g. into " + filepath.Join(s.Dir, "mgmt", "custody-unmapped") + "), then run " + custodyRotateCmd(s.Dir) + " again")
	case err != nil:
		e := fail("custody_rotate_failed", "custody rotate: "+err.Error())
		if _, serr := os.Stat(mgmt.CustodyNewKeyPath(dir)); serr == nil {
			e.Lines = append(e.Lines, "the rotation is unfinished: "+mgmt.CustodyNewKeyPath(dir)+" is next to the old key, and tw-mgmt refuses to start until it is finished")
			return e.withFix("fix the cause, then run " + custodyRotateCmd(s.Dir) + " again: it finishes the rotation where it stopped")
		}
		return e.withFix("fix the cause, then run " + custodyRotateCmd(s.Dir) + " again; custody is as it was")
	}
	emit(f, res, func() {
		verb := "re-sealed"
		if rep.DryRun {
			verb = "would re-seal"
		}
		n := len(rep.Names) - rep.Present
		if rep.Resumed {
			fmt.Printf("✓ custody  %s %d entries under the new key in %s (%d already were: an earlier run was interrupted)\n", verb, n, dir, rep.Present)
		} else {
			fmt.Printf("✓ custody  %s %d entries under a new key in %s\n", verb, n, dir)
		}
		if len(rep.Backfilled) > 0 {
			fmt.Printf("  indexed %d names written before custody_names existed\n", len(rep.Backfilled))
		}
		if len(rep.Partial) > 0 {
			fmt.Printf("  skipped %d unfinished writes (*.tmp) in %s\n", len(rep.Partial), secrets)
		}
		if rep.DryRun {
			fmt.Println("  dry run: nothing written; run it again without --dry-run")
			return
		}
		fmt.Printf("✓ verify   %d entries read back under the new key\n", rep.Verified)
		fmt.Printf("✓ key      %s replaced; the old key is gone from this install\n", mgmt.CustodyKeyPath(dir))
		for _, w := range rep.Warnings {
			fmt.Println("  warning: " + w)
		}
		fmt.Printf("  backups from before (%s, tw backup copies) still hold the old key and the entries it sealed: delete them, or keep them as you keep the state directory\n", filepath.Join(s.Dir, "backups"))
		fmt.Println("  a value the old key could have decrypted is still that value: change the secrets that matter (tw secret put); docs/secrets.md \"Rotating the custody key\"")
		fmt.Println("  next: tw up")
	})
	return nil
}
