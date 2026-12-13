package mgmt

import (
	"testing"
	"time"
)

// TestThrottleRefillSubMillisecond (#956): the bucket stores Last in whole
// ms. Polled every 50 ms, ~0.9 ms past each ms, it must not credit those
// fractions again on every call: at 10/min (burst 1, one token per 6 s),
// the token taken at the start is not back before 6 s of real time.
func TestThrottleRefillSubMillisecond(t *testing.T) {
	t.Parallel()
	c := newFakeClock()
	c.Advance(900 * time.Microsecond)
	th := NewThrottle(10, c)
	if d := th.Reserve(); d != 0 {
		t.Fatalf("a full bucket refused its token (wait %v)", d)
	}
	start := c.Now()
	for i := 1; ; i++ {
		c.Advance(50 * time.Millisecond)
		if th.Reserve() == 0 {
			if el := c.Now().Sub(start); el < 6*time.Second {
				t.Fatalf("token back after %v (%d calls), want ≥ 6 s at 10/min", el, i)
			}
			return
		}
		if i > 200 {
			t.Fatal("no token after 10 s at 10/min")
		}
	}
}
