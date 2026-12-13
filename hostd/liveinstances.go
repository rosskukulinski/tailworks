package hostd

import (
	"errors"
	"os/exec"
	"sync"
	"time"
)

// No child outlives Close (#1110).
//
// Close stopped each workload's active instance and nothing else. A
// deploy's instance becomes active only after its workerd has answered
// the health check (startInstance) and the deploy has switched to it, so
// Close missed an instance whose start was in flight. The deploy then
// switched to it on the closed host, and nothing ever stopped that
// workerd. In tests the env removed the dir under it, and once the test
// binary exited it kept running, reparented to launchd: most of them were
// a move target's ("run-h2"), whose deploy was still starting when the
// test ended. Two more gaps let a child outlive Close: a restart (onExit)
// could publish its new process after stop() had read inst.cmd, and a
// second stop() (Close's, while an undeploy's stop() still waited for
// workerd to exit) returned at once.
//
// So:
//   - every instance joins h.insts before its process starts (startProc,
//     bootVM) and leaves once stop() is done. Close stops every instance
//     still in the set after the workloads; from then on the set refuses
//     newcomers, so a later start fails before it spawns anything;
//   - startProc holds inst.mu from its check of inst.stopping until it
//     has published inst.cmd, and stop() sets stopping before it reads
//     inst.cmd under inst.mu: what stop() signals is the process that
//     runs, or none starts;
//   - stop() returns to every caller only once the instance is stopped;
//   - a one-off workerd (a Pyodide snapshot) runs through runOneOff:
//     Close kills it and waits for it too.

// errHostClosed refuses a start once Close has stopped the host's instances.
var errHostClosed = errors.New("hostd is shutting down")

// errInstanceStopped: stop() began before the instance's process started.
var errInstanceStopped = errors.New("instance stopped")

// liveInstances is the set of instances that may have a process (from
// their first start until stop() is done) and the one-off runs in flight.
type liveInstances struct {
	mu     sync.Mutex
	closed bool
	set    map[*instance]bool
	runs   sync.WaitGroup
	cancel chan struct{} // closed by stopAll: one-off runs are killed
}

func (l *liveInstances) join(inst *instance) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return errHostClosed
	}
	if l.set == nil {
		l.set = map[*instance]bool{}
	}
	l.set[inst] = true
	return nil
}

func (l *liveInstances) leave(inst *instance) {
	l.mu.Lock()
	delete(l.set, inst)
	l.mu.Unlock()
}

// stopAll closes the set, stops every instance still in it (in parallel)
// and kills the one-off runs. It returns once all of them are gone.
func (l *liveInstances) stopAll() int {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		if l.cancel != nil {
			close(l.cancel)
		}
	}
	insts := make([]*instance, 0, len(l.set))
	for inst := range l.set {
		insts = append(insts, inst)
	}
	l.mu.Unlock()
	var wg sync.WaitGroup
	for _, inst := range insts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inst.stop()
		}()
	}
	wg.Wait()
	l.runs.Wait()
	return len(insts)
}

// stopLiveInstances is Close's last step for processes: it stops what the
// workloads' stopAll didn't reach (an instance a deploy is still starting,
// one an undeploy is still stopping) and refuses every start after it.
func (h *Host) stopLiveInstances() {
	if n := h.insts.stopAll(); n > 0 {
		h.log.Info("stopped instances no workload had switched to", "n", n)
	}
}

// startProc starts cmd as inst's process and publishes it (spawn,
// spawnNode), unless inst is stopping or the host is closing. It holds
// inst.mu throughout, so a stop() that begins meanwhile finds the new
// process.
func (inst *instance) startProc(cmd *exec.Cmd) (chan struct{}, error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err := inst.joinLocked(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ex := make(chan struct{})
	inst.cmd, inst.exited, inst.started = cmd, ex, time.Now()
	return ex, nil
}

// joinLocked (inst.mu held) refuses a start once stop() began or the host
// is closing; otherwise inst is in h.insts until its stop() is done.
func (inst *instance) joinLocked() error {
	if inst.stopping.Load() {
		return errInstanceStopped
	}
	return inst.h.insts.join(inst)
}

// left: inst's stop() is done.
func (inst *instance) left() {
	if inst.h != nil {
		inst.h.insts.leave(inst)
	}
}

// runOneOff runs cmd (a one-off workerd) to its exit, killing it after d
// or when Close stops the host's processes. Its exit status isn't an
// error: `workerd test` reports "no tests" (callers check its output).
func (h *Host) runOneOff(cmd *exec.Cmd, d time.Duration) error {
	l := &h.insts
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return errHostClosed
	}
	if l.cancel == nil {
		l.cancel = make(chan struct{})
	}
	cancel := l.cancel
	l.runs.Add(1)
	l.mu.Unlock()
	defer l.runs.Done()
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		return nil
	case <-t.C:
		cmd.Process.Kill()
		<-done
		return errors.New("producing the snapshot took over " + d.String())
	case <-cancel:
		cmd.Process.Kill()
		<-done
		return errHostClosed
	}
}
