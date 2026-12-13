package hostd

import (
	"context"
	"crypto/ed25519"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// install.sh refuses a signed release it can't check because ssh-keygen is
// missing (issue #885). hostd verified the signature already, so on such a
// host it passes --allow-unsigned; with ssh-keygen on PATH it doesn't, and
// install.sh checks the signature again.
func TestSelfUpgradeInstallSSHKeygen(t *testing.T) {
	pub, priv := testReleaseKey(t)
	install := func(t *testing.T, prefix string) string {
		t.Helper()
		tgz := tarGz(t, signRelease(t, priv, "tailworks-0.2.0-linux-amd64", map[string]string{
			"tailworks-0.2.0-linux-amd64/install.sh": "#!/bin/sh\n[ \"$1\" = --prefix ] || exit 3\necho \"$@\" > \"$2/args\"\n",
			"tailworks-0.2.0-linux-amd64/VERSION":    "0.2.0\n",
		}))
		h := &Host{cfg: Config{DataDir: t.TempDir(), SelfUpgrade: true, InstallPrefix: prefix, Restart: func() {}}}
		h.upg.signers = []ed25519.PublicKey{pub}
		p := filepath.Join(t.TempDir(), "tailworks-0.2.0-linux-amd64.tar.gz")
		os.WriteFile(p, tgz, 0o600)
		if err := h.installArtifact(context.Background(), p, filepath.Join(t.TempDir(), "x"), "0.2.0"); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(prefix, "args"))
		if err != nil {
			t.Fatalf("install.sh did not run: %v", err)
		}
		return strings.TrimSpace(string(b))
	}

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("needs sh")
	}
	if _, err := exec.LookPath("ssh-keygen"); err == nil {
		if args := install(t, t.TempDir()); strings.Contains(args, "--allow-unsigned") {
			t.Fatalf("with ssh-keygen on PATH, install.sh got --allow-unsigned: %s", args)
		}
	}
	// A PATH with sh and nothing else: no ssh-keygen.
	bin := t.TempDir()
	if err := os.Symlink(sh, filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if args := install(t, t.TempDir()); !strings.Contains(args, "--allow-unsigned") {
		t.Fatalf("without ssh-keygen, install.sh did not get --allow-unsigned: %s", args)
	}
}
