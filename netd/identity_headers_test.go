package netd

import (
	"net/http"
	"testing"
)

// A caller must not be able to spoof the platform's identity headers, and
// the strip must match the x-tw- / tw- prefixes with their dash: a bare "tw"
// prefix would also eat app headers like Twilio's signature.
func TestStripIdentityHeadersPrefixes(t *testing.T) {
	spoofed := []string{
		"x-tw-caller", "X-Tw-Caller", "x-tw-host", "x-tw-as", "x-tw-exec",
		"Tw-Actor", "Tw-Error", "Tw-MCP-Tools", "tw-anything",
		"cf-connecting-ip", "x-forwarded-for", "tailscale-user-login", "tailnet-assertion",
		// Underscore spellings of every family (FZ-07).
		"X_TW_CF",
		"Tailscale_User_Login",
		"X_Forwarded_For",
		"CF_Connecting_IP",
		"Tailnet_Assertion",
		"X_Real_IP",
		"True_Client_IP",
		"Proxy_Authorization",
	}
	kept := []string{
		"twilio-signature", "X-Twilio-Signature", "x-twitter-token", "twitch-id", "tweak",
		"content-type", "authorization", "x-request-id",
		"twilio_signature", "x_request_id",
	}
	h := http.Header{}
	for _, k := range append(append([]string{}, spoofed...), kept...) {
		h.Set(k, "v")
	}
	stripIdentityHeaders(h)
	for _, k := range spoofed {
		if h.Get(k) != "" {
			t.Errorf("%s survived the strip", k)
		}
	}
	for _, k := range kept {
		if h.Get(k) != "v" {
			t.Errorf("%s was stripped; only x-tw-* and tw-* belong to the platform", k)
		}
	}
}
