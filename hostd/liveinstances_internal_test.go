package hostd

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// startTestProc starts `sh -c script` as inst's process through startProc
// and closes its exited channel when it exits, as spawn's goroutine does.
func startTestProc(t *testing.T, inst *instance, script string) (*exec.Cmd, error) {
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ex, err := inst.startProc(cmd)
	if err != nil {
		return cmd, err
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	go func() { cmd.Wait(); close(ex) }()
	return cmd, nil
}

func liveTestHost() *Host { return &Host{log: slog.New(slog.DiscardHandler)} }

// #1110: nothing starts once stop() began or Close stopped the host's
// instances, so neither can miss a process that starts after it looked.
func TestStartProcRefused(t *testing.T) {
	t.Parallel()
	h := liveTestHost()
	stopped := &instance{h: h, dir: t.TempDir()}
	stopped.stop()
	if cmd, err := startTestProc(t, stopped, "sleep 30"); !errors.Is(err, errInstanceStopped) || cmd.Process != nil {
		t.Fatalf("start after stop(): %v, process %v", err, cmd.Process)
	}
	h.stopLiveInstances()
	if cmd, err := startTestProc(t, &instance{h: h, dir: t.TempDir()}, "sleep 30"); !errors.Is(err, errHostClosed) || cmd.Process != nil {
		t.Fatalf("start after Close: %v, process %v", err, cmd.Process)
	}
	run := exec.Command("sleep", "30")
	if err := h.runOneOff(run, time.Minute); !errors.Is(err, errHostClosed) || run.Process != nil {
		t.Fatalf("one-off run after Close: %v, process %v", err, run.Process)
	}
}

// #1110: Close (stopLiveInstances) stops an instance no workload has
// switched to, and returns once its process is gone, even while another
// stop() of it (an undeploy's) is still waiting for the process to exit.
func TestStopLiveInstances(t *testing.T) {
	t.Parallel()
	h := liveTestHost()
	starting := &instance{h: h, dir: t.TempDir()}
	a, err := startTestProc(t, starting, "exec sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	// This one takes half a second to exit after SIGTERM, like a workerd
	// draining, and an undeploy is already stopping it.
	stopping := &instance{h: h, dir: t.TempDir()}
	b, err := startTestProc(t, stopping, "trap 'sleep 0.5; exit 0' TERM; while :; do sleep 0.05; done")
	if err != nil {
		t.Fatal(err)
	}
	go stopping.stop()
	for !stopping.stopping.Load() {
		time.Sleep(time.Millisecond)
	}
	h.stopLiveInstances()
	for name, c := range map[string]*exec.Cmd{"starting": a, "stopping": b} {
		if alive(c.Process.Pid) {
			t.Errorf("the %s instance's process is still running after stopLiveInstances", name)
		}
	}
	h.insts.mu.Lock()
	n := len(h.insts.set)
	h.insts.mu.Unlock()
	if n != 0 {
		t.Errorf("%d instances left in the set", n)
	}
}

// #1110: Close kills a one-off workerd run (a Pyodide snapshot) and waits
// for it.
func TestStopLiveInstancesKillsRun(t *testing.T) {
	t.Parallel()
	h := liveTestHost()
	started := filepath.Join(t.TempDir(), "started")
	run := exec.Command("/bin/sh", "-c", "touch "+started+"; exec sleep 30")
	done := make(chan error, 1)
	go func() { done <- h.runOneOff(run, time.Minute) }()
	// Not a bound under test: how long the run takes to start.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
	}
	h.stopLiveInstances()
	if alive(run.Process.Pid) {
		t.Fatal("stopLiveInstances returned while the run's process was still running")
	}
	if err := <-done; !errors.Is(err, errHostClosed) {
		t.Fatalf("runOneOff: %v", err)
	}
}
