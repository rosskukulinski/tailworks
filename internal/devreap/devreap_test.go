package devreap

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary doubles as the two processes the tests need:
//
//	DEVREAP_TEST_CHILD=1    a stand-in for workerd: sleeps until killed.
//	DEVREAP_TEST_OWNER=dirs a stand-in for tw dev: Guards each dir (a
//	                        list, os.PathListSeparator), starts a child per
//	                        dir in its own process group (as hostd starts
//	                        workerd) whose command line names the dir,
//	                        prints "ready <pid> ..." and waits to be killed.
func TestMain(m *testing.M) {
	if os.Getenv("DEVREAP_TEST_CHILD") != "" {
		time.Sleep(time.Hour)
		os.Exit(0)
	}
	if dirs := os.Getenv("DEVREAP_TEST_OWNER"); dirs != "" {
		os.Exit(ownerMain(filepath.SplitList(dirs)))
	}
	os.Exit(m.Run())
}

func ownerMain(dirs []string) int {
	exe, _ := os.Executable()
	line := "ready"
	for _, dir := range dirs {
		if err := Guard(dir, Options{Programs: []string{exe}}); err != nil {
			fmt.Println("guard:", err)
			return 1
		}
		c := startChild(exe, dir)
		if err := c.Start(); err != nil {
			fmt.Println("child:", err)
			return 1
		}
		line += " " + strconv.Itoa(c.Process.Pid)
	}
	fmt.Println(line)
	time.Sleep(time.Hour)
	return 0
}

// startOwner runs the owner stand-in for dirs and returns it with its
// children's pids, one per dir.
func startOwner(t *testing.T, dirs ...string) (*exec.Cmd, []int) {
	t.Helper()
	exe, _ := os.Executable()
	own := exec.Command(exe)
	own.Env = append(os.Environ(), "DEVREAP_TEST_OWNER="+strings.Join(dirs, string(os.PathListSeparator)))
	out, _ := own.StdoutPipe()
	if err := own.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { own.Process.Kill(); own.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	f := strings.Fields(line)
	if err != nil || len(f) != len(dirs)+1 || f[0] != "ready" {
		t.Fatalf("owner: %q %v", line, err)
	}
	var kids []int
	for _, s := range f[1:] {
		pid, _ := strconv.Atoi(s)
		kids = append(kids, pid)
		t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	}
	return own, kids
}

func startChild(exe, dir string) *exec.Cmd {
	c := exec.Command(exe, "serve", filepath.Join(dir, "run", "config.capnp"))
	c.Env = append(os.Environ(), "DEVREAP_TEST_CHILD=1", "DEVREAP_TEST_OWNER=")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return c
}

func shortDir(t *testing.T) string {
	d, err := os.MkdirTemp("/tmp", "tw-devreap-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func waitGone(t *testing.T, what string, cond func() bool) {
	t.Helper()
	dl := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(dl) {
			t.Fatalf("%s: still there after 15s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The issue #44 repro: the owner is SIGKILLed; its watchdog kills the
// child and removes the dir.
func TestGuardSIGKILL(t *testing.T) {
	dir := shortDir(t)
	exe, _ := os.Executable()
	own, kids := startOwner(t, dir)
	child := kids[0]
	if got := Processes(dir, exe); len(got) != 1 || got[0] != child {
		t.Fatalf("Processes = %v, want [%d]", got, child)
	}

	own.Process.Signal(syscall.SIGKILL)
	own.Wait()
	waitGone(t, "child", func() bool { return !alive(child) })
	waitGone(t, "dir", func() bool { _, err := os.Stat(dir); return os.IsNotExist(err) })
}

// #1110: a test's cleanup removed its dir while a child its hostd had
// missed still ran, and at exit the watchdog found no owner file there and
// killed nothing. It reaps with the options Guard sent it now: the
// removed dir's child is killed (by command line, with its program from
// Options.Programs). A dir whose owner file names another process by then
// isn't the owner's any more and is left alone.
func TestGuardRemovedDir(t *testing.T) {
	removed, taken, plain := shortDir(t), shortDir(t), shortDir(t)
	own, kids := startOwner(t, removed, taken, plain)
	if err := os.RemoveAll(removed); err != nil {
		t.Fatal(err)
	}
	writeOwner(t, taken, owner{PID: os.Getppid()}) // go test: alive

	own.Process.Signal(syscall.SIGKILL) // closes its end of the watchdog's pipe
	own.Wait()
	waitGone(t, "the removed dir's child", func() bool { return !alive(kids[0]) })
	// The watchdog removes the dirs after its kills.
	waitGone(t, "the plain dir", func() bool { _, err := os.Stat(plain); return os.IsNotExist(err) })
	if !alive(kids[1]) {
		t.Error("the watchdog killed the child of a dir another process owns")
	}
	if _, err := os.Stat(taken); err != nil {
		t.Errorf("the watchdog removed a dir another process owns: %v", err)
	}
}

// Guard records this process as the owner, with the options.
func TestGuardKeep(t *testing.T) {
	dir := shortDir(t)
	if err := Guard(dir, Options{Keep: true}); err != nil {
		t.Fatal(err)
	}
	o, err := readOwner(dir)
	if err != nil || o.PID != os.Getpid() || !o.Keep {
		t.Fatalf("owner = %+v, %v", o, err)
	}
}

func writeOwner(t *testing.T, dir string, o owner) {
	b, _ := json.Marshal(o)
	if err := os.WriteFile(filepath.Join(dir, OwnerFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func deadPID(t *testing.T) int {
	c := exec.Command("/bin/sh", "-c", "exit 0")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	return c.Process.Pid
}

// ReapStale: a dir whose owner is dead is reaped; one whose owner is alive
// (another worktree's tw dev) and one with no owner file are not; and a
// process that isn't one of the dir's programs is never signalled, even if
// its command line names the dir.
func TestReapStale(t *testing.T) {
	exe, _ := os.Executable()
	root := shortDir(t)
	stale, live, legacy := filepath.Join(root, "x-stale"), filepath.Join(root, "x-live"), filepath.Join(root, "x-legacy")
	for _, d := range []string{stale, live, legacy} {
		os.MkdirAll(filepath.Join(d, "run"), 0o700)
	}
	writeOwner(t, stale, owner{PID: deadPID(t), Programs: []string{exe}})
	writeOwner(t, live, owner{PID: os.Getppid(), Programs: []string{exe}}) // go test: alive

	start := func(c *exec.Cmd) *exec.Cmd {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill() })
		return c
	}
	staleChild := start(startChild(exe, stale))
	liveChild := start(startChild(exe, live))
	legacyChild := start(startChild(exe, legacy))
	bystander := start(exec.Command("/bin/sh", "-c", "sleep 60; :", filepath.Join(stale, "run", "workerd.log")))
	time.Sleep(200 * time.Millisecond) // let ps see them

	done := make(chan error, 1)
	go func() { done <- staleChild.Wait() }() // reap the zombie as soon as it dies
	got := ReapStale(filepath.Join(root, "x-*"))
	if len(got) != 1 || got[0] != stale {
		t.Fatalf("ReapStale = %v, want [%s]", got, stale)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("stale dir's child still running")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale dir not removed: %v", err)
	}
	for name, c := range map[string]*exec.Cmd{"live": liveChild, "legacy": legacyChild, "bystander": bystander} {
		if err := c.Process.Signal(syscall.Signal(0)); err != nil {
			t.Errorf("%s process was killed: %v", name, err)
		}
	}
	for _, d := range []string{live, legacy} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s removed: %v", d, err)
		}
	}
}
