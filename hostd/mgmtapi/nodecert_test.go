package mgmtapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNodeCertNotAnObject (#1039): the certificate lookup's "not a
// tailworks object" is ErrNoCert whichever mgmt answers it: no_cert from a
// current mgmt, not_found from one older than no_cert (mid-upgrade), and
// any other 404. A tombstone or a failed lookup is not ErrNoCert.
func TestNodeCertNotAnObject(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status int
		code   string
		noCert bool
	}{
		{404, CodeNoCert, true},
		{404, CodeNotFound, true},
		{404, "unknown_tenant", true}, // any other 404
		{410, CodeKilled, false},
		{500, "internal", false},
	} {
		t.Run(fmt.Sprint(tc.status, tc.code), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"code":%q,"message":"test"}`, tc.code)
			}))
			defer srv.Close()
			c, err := NewClient(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.NodeCert(context.Background(), "tn_1", "nNOBODY")
			if got := errors.Is(err, ErrNoCert); got != tc.noCert || err == nil {
				t.Fatalf("%d %s: err %v, ErrNoCert %v, want %v", tc.status, tc.code, err, got, tc.noCert)
			}
		})
	}
}
