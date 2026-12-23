package fakemgmt

import "net/http"

// QueuePullsInFlight is how many hosts' pulls of a queue are being
// answered now (tests). A pull a host has cancelled still counts until
// the closed connection reaches its handler (#140).
func (s *Server) QueuePullsInFlight(tenantID, queue string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queuePulling[tenantID+"|"+queue]
}

// trackPull counts r as a host's pull in flight until the returned func
// runs. Admin pulls (no workload) don't count.
func (s *Server) trackPull(r *http.Request) func() {
	if r.URL.Query().Get("workload") == "" {
		return func() {}
	}
	k := s.queueKey(r)
	s.mu.Lock()
	if s.queuePulling == nil {
		s.queuePulling = map[string]int{}
	}
	s.queuePulling[k]++
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		s.queuePulling[k]--
		s.mu.Unlock()
	}
}
