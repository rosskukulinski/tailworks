package mgmt

import (
	"sync"
	"time"
)

// Per-caller fairness for the in-flight pool (#881). APILimits.InFlight
// bounds the requests mgmt serves non-host callers at once, all together.
// Alone, that bound is first come, first served: one caller (a tenant
// admin's script, an MCP client) that keeps slow requests open, such as
// POST /v1/tenants/{id}/notifications/test at ~10 s each, holds every slot,
// and every other caller, the operator included, gets 429 until it lets
// go. So each caller (WhoIs node, the rate limiter's key) also has its own
// bound, a share of the pool: with the defaults, 64 of 256. A caller at its
// share is refused while the others still find slots; the pool's bound
// stays, so the total is still capped. Hosts are outside both, as before.

// DefaultAPIInFlightShare divides APILimits.InFlight into one caller's
// default share of it: a quarter.
const DefaultAPIInFlightShare = 4

// inflightPool hands out in-flight slots without waiting: a request that
// finds none is refused, not queued, so a flood costs no memory.
type inflightPool struct {
	total chan struct{} // the pool; nil: no bound on the total
	per   int           // per caller; <= 0: no bound per caller

	mu   sync.Mutex
	held map[string]int // slots held, per caller
}

// newInflightPool bounds the total at total (<= 0: unbounded) and each
// caller at per (<= 0: unbounded).
func newInflightPool(total, per int) *inflightPool {
	p := &inflightPool{per: per, held: map[string]int{}}
	if total > 0 {
		p.total = make(chan struct{}, total)
	}
	return p
}

// acquire takes a slot for key. It returns the function that gives the
// slot back, or the 429 to write: key is at its share, or the pool is full.
func (p *inflightPool) acquire(key string) (release func(), refused *Error) {
	if p.per > 0 {
		p.mu.Lock()
		if p.held[key] >= p.per {
			p.mu.Unlock()
			return nil, rateLimited(time.Second, "caller %s has %d mgmt API requests in flight, the most one non-host caller may have at once; retry after Retry-After", key, p.per)
		}
		p.held[key]++
		p.mu.Unlock()
	}
	if p.total != nil {
		select {
		case p.total <- struct{}{}:
		default:
			p.put(key)
			return nil, rateLimited(time.Second, "mgmt is serving its maximum of %d concurrent API requests from non-host callers; retry after Retry-After", cap(p.total))
		}
	}
	return func() {
		if p.total != nil {
			<-p.total
		}
		p.put(key)
	}, nil
}

// put gives key's per-caller slot back.
func (p *inflightPool) put(key string) {
	if p.per <= 0 {
		return
	}
	p.mu.Lock()
	if p.held[key]--; p.held[key] <= 0 {
		delete(p.held, key)
	}
	p.mu.Unlock()
}
