package mgmt

import (
	"strings"
	"testing"
)

// TestNoCertNotCounted (#1039): the certificate lookup of a caller that is
// no object of the tenant answers 404 no_cert, an expected answer, which
// tw.platform.api.errors doesn't count; a real not_found still counts.
func TestNoCertNotCounted(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	for range 3 {
		h1.fail("GET", "/v1/certificates/nNOCERTCALLER?tenant="+tn.TenantID, nil, 404, "no_cert")
	}
	c.fail("GET", "/v1/objects/obj-nocert-test-missing", nil, 404, "not_found")

	// The registry is per process and shared with other tests, so this
	// checks the series: no test makes a no_cert series, and this one
	// made the not_found one.
	var b strings.Builder
	if err := Metrics().WritePrometheus(&b); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	if strings.Contains(body, `tw_error_code="no_cert"`) {
		t.Fatalf("/metrics counts no_cert:\n%s", body)
	}
	if !strings.Contains(body, `tw_platform_api_errors_total{http_response_status_code="404",tw_error_code="not_found"} `) {
		t.Fatalf("/metrics lacks the not_found series:\n%s", body)
	}
}
