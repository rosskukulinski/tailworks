package vm

// Bounds on what a guest can make hostd hold for it (issue #894). After a
// V8 escape or a container breakout the guest is hostile; the VM confines
// what it reaches, but what the agent keeps per guest connection or stage
// report is hostd's memory, so each is capped.
const (
	// maxGuestStages caps Info.GuestStages. A guest reports about twenty
	// stage times (boot, warm-up, inject, workerd start) plus three per
	// workerd restart, of which the supervisor allows five.
	maxGuestStages = 64
	// maxGuestStageKey bounds a stage name ("workerd_listen#5" is 16 bytes).
	maxGuestStageKey = 64
	// maxGuestHandshakes caps the guest connections waiting for their
	// first line at once (route: a 64 KiB reader each, for up to 30 s).
	// guestd opens one control connection, plus one stream per exec the
	// host asked for, and writes the first line at once.
	maxGuestHandshakes = 64
)

// mergeGuestStages copies src into dst within the bounds: a key longer
// than maxGuestStageKey is dropped, and a new key is dropped once dst
// holds maxGuestStages (a key already there is still updated). It
// returns dst, allocated if nil.
func mergeGuestStages(dst, src map[string]float64) map[string]float64 {
	if dst == nil {
		dst = make(map[string]float64, min(len(src), maxGuestStages))
	}
	for k, v := range src {
		if len(k) > maxGuestStageKey {
			continue
		}
		if _, known := dst[k]; !known && len(dst) >= maxGuestStages {
			continue
		}
		dst[k] = v
	}
	return dst
}
