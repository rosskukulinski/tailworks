package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/schema"
)

// TestRemoteStatusListFails: a linked tw status whose deployments (or
// hosts, or tenants) list fails says that list is unknown, with the error,
// and is not healthy. It used to read a failed request as an empty list and
// print "healthy · 0 deployments" (#670).
func TestRemoteStatusListFails(t *testing.T) {
	for _, failing := range []string{"", "/v1/deployments", "/v1/hosts", "/v1/tenants"} {
		t.Run("fail"+strings.ReplaceAll(failing, "/", "_"), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("content-type", "application/json")
				if failing != "" && r.URL.Path == failing {
					w.WriteHeader(503)
					fmt.Fprint(w, `{"code":"store_unavailable","message":"the store is unavailable or contended; retry"}`)
					return
				}
				switch r.URL.Path {
				case "/v1/whoami":
					fmt.Fprint(w, `{"kind":"admin","admin":true,"actor":"dev@example.com","tenants":[],"approveGrants":[],"mgmt":{"tailnet":"x.ts.net"}}`)
				case "/v1/tenants":
					fmt.Fprint(w, `{"items":[{"tenantID":"tn_x","tailnet":"x.ts.net","mintMode":"oauth"}]}`)
				case "/v1/hosts":
					fmt.Fprintf(w, `{"items":[{"hostID":"h1","tiers":["process"],"lastSeen":%d}]}`, time.Now().UnixMilli())
				case "/v1/deployments":
					fmt.Fprint(w, `{"items":[{"deploymentID":"d1","tenantID":"tn_x","workload":"agent","status":"active"}]}`)
				default:
					fmt.Fprint(w, `{"items":[]}`)
				}
			}))
			defer srv.Close()
			s := &state{Dir: t.TempDir(), Link: &Link{Endpoint: srv.URL}}

			f := newFlags("status")
			f.parse([]string{"--json"})
			out, err := captureStdout(t, func() error { return remoteStatus(f, s) })
			var v map[string]any
			if jerr := json.Unmarshal([]byte(out), &v); jerr != nil {
				t.Fatalf("tw status --json: %v\n%s", jerr, out)
			}
			if probs, serr := schema.CheckCLI("status", v); serr != nil || len(probs) > 0 {
				t.Fatalf("schema: %v %v", probs, serr)
			}
			if failing == "" {
				if err != nil || v["healthy"] != true {
					t.Fatalf("all lists work: healthy %v, err %v\n%s", v["healthy"], err, out)
				}
			} else if err == nil || !strings.Contains(err.Error(), "store_unavailable") || v["healthy"] != false {
				t.Fatalf("%s fails: healthy %v, err %v\n%s", failing, v["healthy"], err, out)
			}
			key := map[string]string{"/v1/hosts": "hostsError", "/v1/tenants": "tenantsError"}[failing]
			if key != "" && !strings.Contains(fmt.Sprint(v[key]), "store_unavailable") {
				t.Fatalf("--json %s: %v", key, v[key])
			}
			if failing == "/v1/deployments" {
				tn := v["tenants"].([]any)[0].(map[string]any)
				if !strings.Contains(fmt.Sprint(tn["deploymentsError"]), "store_unavailable") {
					t.Fatalf("--json tenants[0].deploymentsError: %v", tn)
				}
			}

			s.remoteTenants = nil
			txt, _ := captureStdout(t, func() error { return remoteStatus(newFlags("status"), s) })
			want := map[string][]string{
				"":                {"tw status · healthy · ", "· 1 deployment (tw ls)"},
				"/v1/deployments": {"tw status · unhealthy · ", "✗ tenant      x.ts.net (tn_x, mint mode", "deployments unknown: could not list them: mgmt: store_unavailable"},
				"/v1/hosts":       {"tw status · unhealthy · ", "✗ hosts       unknown: could not list them: mgmt: store_unavailable", "· 1 deployment (tw ls)"},
				"/v1/tenants":     {"tw status · unhealthy · ", "✗ tenants     unknown: could not list them: mgmt: store_unavailable"},
			}[failing]
			for _, w := range want {
				if !strings.Contains(txt, w) {
					t.Errorf("tw status: no %q in\n%s", w, txt)
				}
			}
			if failing != "" && strings.Contains(txt, "0 deployments") {
				t.Errorf("a failed list must not read as 0 deployments:\n%s", txt)
			}
		})
	}
}
