package mgmtd

import (
	"net/http"

	"github.com/rosskukulinski/tailworks/internal/obs"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// MetricsHandler is GET /metrics: mgmt's registry and every registry added
// with AddMetrics (ADR-045).
func (rt *Runtime) MetricsHandler() http.Handler {
	return mgmt.MetricsHandler(func() obs.Gatherers {
		rt.metricsMu.Lock()
		defer rt.metricsMu.Unlock()
		return append(obs.Gatherers(nil), rt.extraMetrics...)
	})
}

// AddMetrics serves r with mgmt's metrics (the embedded host's registry in
// single-process tw up, whose host has no node of its own).
func (rt *Runtime) AddMetrics(r *obs.Registry) {
	rt.metricsMu.Lock()
	defer rt.metricsMu.Unlock()
	rt.extraMetrics = append(rt.extraMetrics, r)
}

// withMetrics answers GET /metrics on the -local-dev unix socket too, in
// front of the API handler h (and behind the socket's host token, like
// every request on it; hostd's operator socket does the same): a
// local-dev mgmt has no tailnet node to serve port 9464, and tw dev and
// the e2e suites scrape it there.
func (rt *Runtime) withMetrics(h http.Handler) http.Handler {
	metrics := rt.MetricsHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			metrics.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}
