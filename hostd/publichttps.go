package hostd

// Public routes need HTTPS certificates (ADR-029 D6 step 3, #1119).
//
// Funnel serves HTTPS only, with the public node's own ts.net certificate,
// so the "public" routes of tailworks.jsonc can't be served on a tailnet
// that issues no HTTPS certificates: HTTPS Certificates or MagicDNS is off,
// or the control server issues none (Headscale; mgmt refuses public routes
// on a Headscale-profile tenant before they get here, profile_unsupported).
// Such a deploy used to come up anyway, and its Funnel listener failed to
// open on every sync (public.go). Now the deploy refuses it with
// https_required before it replaces the active deployment, which keeps
// serving, as tailnet.https does (tailnethttps.go):
//
//   - When the assignment carries Public (exposed or not), the deploy waits
//     for the workload node, then asks netd's certificate source about it
//     (netd.Registry.CheckHTTPSCerts). That is the check the tailnet HTTPS
//     listener makes, with the same test seam (Config.TailnetHTTPSCert).
//   - HTTPS certificates are a tailnet-wide setting, and the public node
//     starts only once the deployment is active (applyPublic), so the
//     workload node answers for it.
//   - The other half of step 3, the public node's funnel attribute, is not
//     checked here. The deploy preflight refuses a readable policy without
//     it (funnel_required), and tw doctor's funnel_attr row reports it.

import (
	"context"
	"fmt"
	"net/http"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
)

// errStatus entry (http.go) for https_required, for when one reaches a
// hostd response (asAPIError) rather than a deployment's status.
func init() { errStatus["https_required"] = http.StatusPreconditionFailed }

// checkPublicHTTPS refuses a deployment that declares public routes on a
// tailnet that issues no HTTPS certificates. It runs before the deployment
// replaces the active one: a refusal fails the deployment, and the active
// one, if any, keeps serving as it was.
func (h *Host) checkPublicHTTPS(ctx context.Context, t *tenant, wl *object, pub *mgmtapi.PublicAssignment) error {
	if pub == nil || t == nil || t.reg == nil || wl == nil {
		return nil
	}
	if err := h.waitReady(ctx, wl, tailnetHTTPSReadyWait); err != nil {
		return fmt.Errorf("public routes: workload node: %w", err)
	}
	err := t.reg.CheckHTTPSCerts(ctx, wl.NetdID)
	if e, ok := netd.AsError(err); ok && e.Code == netd.CodeTailnetHTTPSUnavailable {
		return &apiError{Code: "https_required", Detail: "public routes need HTTPS certificates (Funnel serves HTTPS only), and this tailnet issues none: " +
			"enable HTTPS Certificates in the admin console (DNS page; MagicDNS must be on too) and deploy again, or remove \"public\" from tailworks.jsonc"}
	}
	if err != nil {
		return fmt.Errorf("public routes: checking the tailnet's HTTPS certificates: %w", err)
	}
	return nil
}
