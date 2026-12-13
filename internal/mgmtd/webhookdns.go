package mgmtd

// Tailnet name resolution for webhook delivery (mgmt/webhook_dial.go,
// issue #878). tsnet.Server.Dial resolves a name itself, and for one
// MagicDNS doesn't know it asks the system resolver and dials the answer
// on the host's network: a webhook at http://printer/ would reach the LAN
// as if it were a tailnet peer. So mgmt resolves a tailnet name first,
// through the node's own resolver (the LocalAPI's dns-query: MagicDNS,
// Tailscale Services included), checks that every answer is a tailnet
// address that is not mgmt's own, and dials the checked address.

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
	"tailscale.com/client/local"
)

// tailnetResolver is mgmt.Config.TailnetResolve over the node's LocalAPI:
// the A and AAAA answers of the node's resolver. A one-label name gets the
// tailnet's MagicDNS suffix.
func tailnetResolver(lc *local.Client, suffix string) func(ctx context.Context, host string) ([]netip.Addr, error) {
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		name := strings.TrimSuffix(strings.ToLower(host), ".")
		if !strings.Contains(name, ".") && suffix != "" {
			name += "." + strings.Trim(strings.ToLower(suffix), ".")
		}
		var out []netip.Addr
		var errs []error
		for _, qt := range []string{"A", "AAAA"} {
			msg, _, err := lc.QueryDNS(ctx, name+".", qt)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			as, err := dnsAnswers(msg)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			out = append(out, as...)
		}
		if len(out) == 0 {
			if len(errs) > 0 {
				return nil, errors.Join(errs...)
			}
			return nil, fmt.Errorf("%s: no address on the tailnet", name)
		}
		return out, nil
	}
}

// dnsAnswers returns the A and AAAA records in the answer section of a
// DNS response.
func dnsAnswers(msg []byte) ([]netip.Addr, error) {
	var p dnsmessage.Parser
	if _, err := p.Start(msg); err != nil {
		return nil, err
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, err
	}
	var out []netip.Addr
	for {
		h, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch h.Type {
		case dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return nil, err
			}
			out = append(out, netip.AddrFrom4(r.A))
		case dnsmessage.TypeAAAA:
			r, err := p.AAAAResource()
			if err != nil {
				return nil, err
			}
			out = append(out, netip.AddrFrom16(r.AAAA))
		default:
			if err := p.SkipAnswer(); err != nil {
				return nil, err
			}
		}
	}
}
