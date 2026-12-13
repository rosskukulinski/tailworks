package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw doctor's custody_key check (issue #971): the file custody key's age,
// its mode, and that no rotation was left unfinished. custody.key is
// written once, by tw-mgmt's first start, and replaced only by
// `tw custody rotate`, so its modification time is the last rotation (or
// the install). The key is a long-lived secret with no expiry of its own:
// the longer it stays in use, the longer any copy of the state directory
// stays useful, so past custodyKeyMaxAgeDays the check warns, the way
// workerd_age does for the workerd pin. docs/secrets.md "Rotating the
// custody key" says when to rotate before that.

const custodyKeyMaxAgeDays = 365

var reCustodyAge = regexp.MustCompile(`, (\d+ days?) old`)

func doctorCustodyKey(s *state, now time.Time) (status, detail, fix string) {
	switch {
	case s == nil || (!s.configured() && !s.remote()):
		return "skip", "tw up not run here", ""
	case s.remote():
		return "skip", "this machine is linked to " + s.Link.Endpoint + ": mgmt's custody is on that host (run tw doctor there)", ""
	case s.Cfg.joined():
		return "skip", "host joined to mgmt " + s.Cfg.JoinMgmtURL + " (tw up --join): custody is on the mgmt machine", ""
	case s.Cfg.Custody == "setec":
		return "info", "setec custody (" + s.Cfg.SetecURL + "): no custody key on this machine; setec seals its own store and manages that key", ""
	}
	return custodyKeyCheck(filepath.Join(s.Dir, "mgmt", "custody"), s.Dir, now)
}

// custodyKeyCheck is the check for the file custody in dir at now.
// stateDir is the install's, named in the fix.
func custodyKeyCheck(dir, stateDir string, now time.Time) (string, string, string) {
	keyPath, newPath := mgmt.CustodyKeyPath(dir), mgmt.CustodyNewKeyPath(dir)
	if _, err := os.Stat(newPath); err == nil {
		return "fail", "a custody key rotation was interrupted: " + newPath + " is next to " + keyPath + ", and the entries are sealed under one key or the other; tw-mgmt refuses to open custody until it is finished",
			"with tailworks stopped: " + custodyRotateCmd(stateDir) + " (it finishes the rotation), then tw up"
	}
	st, err := os.Stat(keyPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "skip", "no " + keyPath + " yet: tw-mgmt creates it on its first start", ""
	case err != nil:
		return "warn", "can't read " + keyPath + ": " + err.Error(), ""
	case st.Mode().Perm()&0o077 != 0:
		return "fail", fmt.Sprintf("%s has mode %#o: other users can read the key that seals every secret, and tw-mgmt refuses it", keyPath, st.Mode().Perm()), "chmod 600 " + keyPath
	case st.Size() != 32:
		return "fail", fmt.Sprintf("%s is %d bytes, not the 32 of an AES-256 key; tw-mgmt refuses it", keyPath, st.Size()), "tw down, tw restore <backup> --yes (a backup from before it was damaged), tw up"
	}
	days := int(now.UTC().Sub(st.ModTime()).Hours() / 24)
	if days < 0 {
		days = 0
	}
	unit := "days"
	if days == 1 {
		unit = "day"
	}
	detail := fmt.Sprintf("%s (file custody, AES-256-GCM) was created or last rotated on %s, %d %s old", keyPath, st.ModTime().UTC().Format("2006-01-02"), days, unit)
	if days > custodyKeyMaxAgeDays {
		return "warn", detail + fmt.Sprintf("; past %d days: a key this old has had that long to be copied, and a copy of the state directory decrypts every secret until the key is rotated", custodyKeyMaxAgeDays),
			"tw down, " + custodyRotateCmd(stateDir) + ", tw up (docs/secrets.md \"Rotating the custody key\")"
	}
	return "ok", detail, ""
}
