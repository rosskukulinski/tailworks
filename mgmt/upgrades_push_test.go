package mgmt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPushJSONNoAnswer (#751): the upgrade push passes no answer value; a
// 2xx is success, so the run moves on to wait instead of pushing again.
func TestPushJSONNoAnswer(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(202)
		w.Write([]byte(`{"ok":true,"installing":"9.9.9"}`))
	}))
	defer srv.Close()
	m := &Mgmt{pushURLs: map[string]string{"h1": srv.URL}}
	if err := m.pushJSON(context.Background(), "h1", "/v1/push/upgrade", map[string]string{"version": "9.9.9"}, nil); err != nil {
		t.Fatalf("pushJSON with no answer value: %v", err)
	}
	var out struct{ Installing string }
	if err := m.pushJSON(context.Background(), "h1", "/v1/push/upgrade", nil, &out); err != nil || out.Installing != "9.9.9" || n != 2 {
		t.Fatalf("pushJSON with an answer value: %v %+v (%d calls)", err, out, n)
	}
}
