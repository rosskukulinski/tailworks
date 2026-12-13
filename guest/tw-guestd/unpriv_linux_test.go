//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// TestWorkerdNotRoot (issue #893): guestd starts workerd as the guest's
// unprivileged workerd user, never with its own root credentials, and the
// config drive (the control-channel token is on it) is root-only once
// guestd has read it. Everywhere, the test checks the command guestd
// builds, the drive's mode and the image's passwd (guest/build-image.sh
// must name the same uid); as root (`sudo go test`, or the guest) it also
// runs children with workerd's credentials and checks what they can open.
func TestWorkerdNotRoot(t *testing.T) {
	cmd := workerdCmd("--version")
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Credential == nil {
		t.Fatal("workerd would run with guestd's own credentials (root)")
	}
	cred := cmd.SysProcAttr.Credential
	if cred.Uid == 0 || cred.Gid == 0 {
		t.Fatalf("workerd credentials uid %d gid %d: root", cred.Uid, cred.Gid)
	}
	if cred.NoSetGroups || len(cred.Groups) != 0 {
		t.Fatalf("workerd would keep root's supplementary groups: %+v", cred)
	}
	if cmd.Path != workerdBin || cmd.Dir != proto.AppDir {
		t.Fatalf("workerd command %q in %q, want %s in %s", cmd.Path, cmd.Dir, workerdBin, proto.AppDir)
	}

	// The image gives that uid a name and a group.
	img, err := os.ReadFile("../build-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("%s:x:%d:%d:", workerdUser, workerdUID, workerdGID),
		fmt.Sprintf("%s:x:%d:", workerdUser, workerdGID),
	} {
		if !strings.Contains(string(img), want) {
			t.Errorf("guest/build-image.sh: no %q (the workerd user's passwd and group entries)", want)
		}
	}

	// The config drive, once read, is root-only.
	dir := t.TempDir()
	for _, d := range []string{dir, filepath.Dir(dir)} {
		os.Chmod(d, 0o755) // t.TempDir is 0700: let the workerd uid reach the files below
	}
	dev := filepath.Join(dir, "vdb")
	if err := os.WriteFile(dev, []byte("the config drive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := lockConfigDrive(dev); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dev)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("config drive mode %v after guestd read it, want 0600", fi.Mode().Perm())
	}
	if st := fi.Sys().(*syscall.Stat_t); os.Geteuid() == 0 && (st.Uid != 0 || st.Gid != 0) {
		t.Fatalf("config drive owner %d:%d, want root", st.Uid, st.Gid)
	}

	if os.Geteuid() != 0 {
		t.Log("not root: the checks that exec a child as the workerd user need `sudo go test` (or the guest)")
		return
	}
	// A child with workerd's credentials runs as that uid, reads a
	// world-readable file next to the drive (so the refusal below means
	// something) and can't open the drive.
	public := filepath.Join(dir, "public")
	if err := os.WriteFile(public, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := func(name string) string {
		p, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("no %s on this machine: %v", name, err)
		}
		return p
	}
	out, err := unprivCmd(bin("id"), "-u").Output()
	if err != nil || strings.TrimSpace(string(out)) != strconv.Itoa(workerdUID) {
		t.Fatalf("id -u as workerd: %q %v, want %d", out, err, workerdUID)
	}
	if out, err := unprivCmd(bin("cat"), public).Output(); err != nil || string(out) != "ok" {
		t.Fatalf("cat of a public file as workerd: %q %v", out, err)
	}
	if out, err := unprivCmd(bin("cat"), dev).CombinedOutput(); err == nil {
		t.Fatalf("the config drive is readable as workerd: %q", out)
	}
	// Files root extracted for workerd (0600 and 0700, as extractTar
	// writes them) become workerd's: the app dir and a DO volume written
	// before workerd ran unprivileged.
	app := filepath.Join(dir, "app")
	if err := os.MkdirAll(filepath.Join(app, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(app, "sub", "config.capnp")
	if err := os.WriteFile(cfg, []byte("config"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := unprivCmd(bin("cat"), cfg).CombinedOutput(); err == nil {
		t.Fatalf("root's 0600 file is readable as workerd before the hand-over: %q", out)
	}
	if err := handToWorkerd(app); err != nil {
		t.Fatal(err)
	}
	if out, err := unprivCmd(bin("cat"), cfg).Output(); err != nil || string(out) != "config" {
		t.Fatalf("cat of the handed-over app dir as workerd: %q %v", out, err)
	}
	for _, p := range []string{app, filepath.Join(app, "sub"), cfg} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st := fi.Sys().(*syscall.Stat_t); st.Uid != workerdUID || st.Gid != workerdGID {
			t.Fatalf("%s owned by %d:%d after the hand-over, want %d:%d", p, st.Uid, st.Gid, workerdUID, workerdGID)
		}
	}
}
