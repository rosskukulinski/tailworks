package hostd

import "net/netip"

// addPublicGeo adds request.cf geolocation fields (country, city,
// latitude, …; internal/geoip, ADR-geoip) to a public (Funnel) request's cf
// blob, looked up from tailscale.requester.ip, which netd takes from the
// Funnel transport (a client can't set it). Tailnet requests get none: a
// 100.x caller has no location. A key netd or hostd already set is never
// replaced, and a field the database lacks stays absent.
func (h *Host) addPublicGeo(blob map[string]any) {
	if h.cfg.GeoIP == nil || !publicBlob(blob) {
		return
	}
	ts, _ := blob["tailscale"].(map[string]any)
	rq, _ := ts["requester"].(map[string]any)
	s, _ := rq["ip"].(string)
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return
	}
	for k, v := range h.cfg.GeoIP(ip) {
		if _, taken := blob[k]; !taken {
			blob[k] = v
		}
	}
}
