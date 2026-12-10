package main

import (
	"context"
	"fmt"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw status on a joined host (tw up --join, up_join.go): the supervisor and
// the host agent, and the mgmt it is joined to. There is no local mgmt, so
// its absence is not an error: healthy means the supervisor runs and the
// host agent answers (it has joined and reached mgmt to start).

// statusJoinedResult is tw status --json on a joined host: the host's
// statusResult fields (mgmt false, no tenant) and mgmt's URL.
type statusJoinedResult struct {
	statusResult
	JoinedTo string `json:"joinedTo"`
	// SelfUpgrade: fleet upgrade runs install releases here
	// (up_join_upgrade.go); otherwise they show an operator step.
	SelfUpgrade bool `json:"selfUpgrade"`
}

func statusJoined(f *flags, s *state) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := statusResult{StateDir: s.Dir, Tailnet: s.Cfg.Tailnet, Objects: map[string]int{}, Mode: ModeJoined, Transport: s.transport(),
		Tenants: []tenantStatus{}, Workloads: []hostd.WorkloadStatus{}}
	r.Supervisor = s.supervisorAlive()
	var hv hostd.StatusView
	hostOK := r.Supervisor && s.hostd().Do(ctx, "GET", "/v1/status", nil, &hv) == nil
	r.Host = hostOK
	if hostOK {
		r.HostStatus = "live"
		r.Workloads = append(r.Workloads, hv.Workloads...)
		for _, o := range hv.Objects {
			r.Objects[o.Status]++
		}
	}
	r.Containers = hv.Containers
	r.WorkerInternet = cmpOr(hv.WorkerInternet, s.Cfg.workerInternet())
	r.Healthy = r.Supervisor && r.Host
	r.UnsafeFlags = unsafeFlags(s.Cfg)
	ju := joinUpgradeHere() // up_join_upgrade.go
	emit(f, statusJoinedResult{statusResult: r, JoinedTo: s.Cfg.JoinMgmtURL, SelfUpgrade: ju.Self}, func() {
		fmt.Printf("tw status · %s · %s · host joined to %s\n", statusVerdict(r.Healthy), s.Dir, s.Cfg.JoinMgmtURL)
		fmt.Printf("%s supervisor  pid %d\n", statusMark(r.Supervisor), s.supervisorPID())
		fmt.Printf("· mgmt        on another machine: %s (control %s)\n", s.Cfg.JoinMgmtURL, s.Cfg.ControlURL)
		fmt.Printf("%s host        %s (own node %s, %s) · %s\n", statusMark(r.Host), s.Cfg.HostID, mgmt.HostNodeName(s.Cfg.HostID), mgmt.HostTag, objectsLabel(r.Objects))
		fmt.Printf("· upgrades    %s\n", joinUpgradeLine(ju))
		printWorkerInternetNotable(s.Cfg.workerInternet(), hv.WorkerInternet, hv.WorkerInternetProblem) // status_view.go
		var running *bool
		if hostOK {
			running = &hv.InsecureSharedHost
		}
		printSavedFlags(s.Cfg, s.Dir, 12, running) // up_unsafe.go
		for _, w := range r.Workloads {
			fmt.Printf("  workload    %s · %s\n", w.Workload, w.Status)
		}
	})
	if !r.Healthy {
		return fail("unhealthy", "the host agent is not running in "+s.Dir).withFix("tw logs --component hostd", "tw up")
	}
	return nil
}

// doctorJoinedTransport is tw doctor's transport row on a joined host.
func doctorJoinedTransport(s *state) (string, string, string) {
	d := "tsnet: the host agent on its own node " + mgmt.HostNodeName(s.Cfg.HostID) + " (" + mgmt.HostTag + "), joined to mgmt " + s.Cfg.JoinMgmtURL + " on another machine (no mgmt here)"
	d += "; " + joinUpgradeLine(joinUpgradeHere()) // up_join_upgrade.go
	if !s.supervisorAlive() {
		return "info", d + "; not running", "tw up"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.hostd().Do(ctx, "GET", "/v1/status", nil, nil); err != nil {
		return "fail", d + "; the host agent is not answering: " + firstLine(err.Error()), "tw logs --component hostd"
	}
	return "ok", d + "; the host agent answers", ""
}

// waitJoinedHealthy is tw upgrade's health gate on a joined host: the
// supervisor (the new release's tw) runs and its host agent answers. The
// deployments' gate is mgmt's, on its own machine.
func waitJoinedHealthy(s *state, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	last := "not running"
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		if !s.supervisorAlive() {
			last = "the supervisor is not running"
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := s.hostd().Do(ctx, "GET", "/v1/status", nil, nil)
		cancel()
		if err == nil {
			return nil
		}
		last = "host agent: " + firstLine(err.Error())
	}
	return fmt.Errorf("%s after %v", last, timeout)
}
