package mgmt

// workloads is the host's active deployments (`tw host ls` WORKLOADS,
// #837): what the heartbeat reports, else (a hostd from before it
// reported them) its deployments in a live state, as hostd counts them.
func (rep HostReport) workloads() int {
	if rep.Workloads != nil {
		return max(*rep.Workloads, 0)
	}
	n := 0
	for _, d := range rep.Deployments {
		switch d.Status {
		case "active", "starting", "crashloop":
			n++
		}
	}
	return n
}
