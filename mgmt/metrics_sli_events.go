package mgmt

import (
	"context"
	"sort"
	"sync"

	"github.com/rosskukulinski/tailworks/internal/obs"
)

// Platform events that had no metric to alert on (issue #903): the audit
// chain's verification verdict and hosts outside the version window. Both
// join the SLI registry of metrics_sli.go, in its style: a condition is a
// 0/1 gauge, a gauge is an in-memory read or one small-table read at the
// scrape, and the site that knows the answer calls one line.
//
//   - tw.platform.audit.chain_ok{tw.audit.chain}: the last VerifyChain of
//     each chain on this replica (service.go). A host's chain is verified
//     every time the host sends records (POST /v1/audit); the mgmt chain
//     when someone asks (tw audit, GET /v1/audit/verification, the
//     console), so the gauge is as current as the last verification.
//   - tw.platform.hosts.skewed: registered hosts outside the version window
//     (GET /v1/status versions.skewed, ADR-041 §7), read from the hosts
//     table at the scrape as tw.platform.hosts is.
var sliEvents = newSLIEventMetrics(metrics.reg)

type sliEventMetrics struct {
	mu     sync.Mutex
	chains map[string]bool // chain → its last verification passed
}

func newSLIEventMetrics(r *obs.Registry) *sliEventMetrics {
	s := &sliEventMetrics{chains: map[string]bool{}}
	r.GaugeFunc("tw.platform.audit.chain_ok", "1", "1 while the last verification of the chain on this replica passed, 0 when it found a modified, removed or reordered record (brokenAt) or could not read the chain; absent until the chain is verified.",
		[]string{"tw.audit.chain"}, s.chainOK)
	r.GaugeFunc("tw.platform.hosts.skewed", "{host}", "Registered hosts outside the version window (GET /v1/status versions.skewed): placement skips them until they are upgraded.",
		nil, s.hostsSkewed)
	return s
}

// chainVerified records a chain's verification verdict (Mgmt.VerifyChain).
func (s *sliEventMetrics) chainVerified(st ChainStatus) {
	if st.Chain == "" {
		return
	}
	s.mu.Lock()
	s.chains[st.Chain] = st.OK
	s.mu.Unlock()
}

func (s *sliEventMetrics) chainOK(emit func(float64, ...string)) {
	s.mu.Lock()
	chains := make([]string, 0, len(s.chains))
	for c := range s.chains {
		chains = append(chains, c)
	}
	sort.Strings(chains)
	for _, c := range chains {
		emit(boolGauge(s.chains[c]), c)
	}
	s.mu.Unlock()
}

// hostsSkewed counts the registered hosts outside the version window, the
// ones GET /v1/status lists in versions.skewed. One read of the hosts
// table, as hostsByStatus makes.
func (m *Mgmt) hostsSkewed(ctx context.Context) (int, error) {
	hosts, err := m.store.ListHosts(ctx, Page{})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, h := range hosts {
		if m.hostSkew(h) != "" {
			n++
		}
	}
	return n, nil
}

func (s *sliEventMetrics) hostsSkewed(emit func(float64, ...string)) {
	m := sli.cur.Load()
	if m == nil || m.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, scrapeTimeout)
	defer cancel()
	n, err := m.hostsSkewed(ctx)
	if err != nil {
		return // the store is the problem; tw.platform.store.errors says so
	}
	emit(float64(n))
}
