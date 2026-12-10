package main

import (
	"bytes"
	"flag"
	"log/slog"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/internal/hostdrun"
)

// -default-tier is hidden from -help; process is ignored with a warning and
// microvm is refused, never silently downgraded.
func TestHostdDeprecatedDefaultTier(t *testing.T) {
	fs := flag.NewFlagSet("tw-hostd", flag.ContinueOnError)
	var out bytes.Buffer
	fs.SetOutput(&out)
	flags := hostdrun.RegisterFlags(fs, t.TempDir())
	dep := hostdDeprecatedFlags(fs, flags.Sections)
	fs.Usage()
	if strings.Contains(out.String(), "default-tier") || !strings.Contains(out.String(), "-mgmt") {
		t.Errorf("usage:\n%s", out.String())
	}
	if err := fs.Parse([]string{"-default-tier", "microvm"}); err != nil || *dep.defaultTier != "microvm" {
		t.Fatalf("parse: %v %q", err, *dep.defaultTier)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	if err := hostdCheckDefaultTier("", log); err != nil {
		t.Errorf("unset: %v", err)
	}
	if err := hostdCheckDefaultTier("process", log); err != nil || !strings.Contains(logs.String(), "deprecated") {
		t.Errorf("process: %v, logs %q", err, logs.String())
	}
	if err := dep.check(fs, log); err == nil || !strings.Contains(err.Error(), "tw tenant set") {
		t.Errorf("microvm: %v", err)
	}
}

// The flags removed in #489 still parse, are hidden from -help, change
// nothing, and are named in a warning.
func TestHostdIgnoredFlags(t *testing.T) {
	fs := flag.NewFlagSet("tw-hostd", flag.ContinueOnError)
	var out bytes.Buffer
	fs.SetOutput(&out)
	flags := hostdrun.RegisterFlags(fs, t.TempDir())
	dep := hostdDeprecatedFlags(fs, flags.Sections)
	fs.Usage()
	var args []string
	for _, f := range hostdIgnoredFlags {
		if strings.Contains(out.String(), "-"+f.name+" ") {
			t.Errorf("-%s listed in -help", f.name)
		}
		args = append(args, "-"+f.name, "/x")
	}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	o, err := flags.Options(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if o.VM.Kernel != "" || o.VM.Helper != "" || o.ContainerImageCache != "" || o.InstallPrefix != "" {
		t.Errorf("an ignored flag reached Options: %+v", o.VM)
	}
	var logs bytes.Buffer
	if err := dep.check(fs, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	for _, f := range hostdIgnoredFlags {
		if !strings.Contains(logs.String(), "-"+f.name+" is deprecated and ignored") {
			t.Errorf("no warning for -%s:\n%s", f.name, logs.String())
		}
	}
}

// -help groups the flags; the timing defaults are the hostd constants.
func TestHostdHelpSections(t *testing.T) {
	fs := flag.NewFlagSet("tw-hostd", flag.ContinueOnError)
	var out bytes.Buffer
	fs.SetOutput(&out)
	flags := hostdrun.RegisterFlags(fs, t.TempDir())
	hostdDeprecatedFlags(fs, flags.Sections)
	fs.Usage()
	got := out.String()
	at := 0
	for _, s := range []string{"Identity and topology:", "Timing:", "Security:", "Process tier:", "microVM tier:", "Containers:", "R2 backend:", "Replicated Durable Object storage:", "Development and test:"} {
		i := strings.Index(got[at:], "\n"+s+"\n")
		if i < 0 {
			t.Fatalf("section %q missing or out of order:\n%s", s, got)
		}
		at += i
	}
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	o, err := flags.Options(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if o.Heartbeat != hostd.DefaultHeartbeat || o.KillTombstone != hostd.DefaultKillTombstone {
		t.Errorf("heartbeat %s, kill tombstone %s", o.Heartbeat, o.KillTombstone)
	}
}

func TestHostdVMEnv(t *testing.T) {
	env := map[string]string{"TW_VM_KERNEL": "/k", "TW_VM_HELPER": "/nonexistent", "TW_VZ_VMM": "/vz"}
	v := hostdVMEnv(hostdrun.VMOptions{Rootfs: "/keep"}, func(k string) string { return env[k] })
	if v.Kernel != "/k" || v.Helper != "/nonexistent" || v.VzVMM != "/vz" || v.Rootfs != "/keep" {
		t.Errorf("%+v", v)
	}
}
