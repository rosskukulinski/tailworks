package hostd

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
)

func testUpgradeOrder(v string, downgrade bool) UpgradeOrder {
	return UpgradeOrder{RunID: "up_test", Version: v, Name: "tailworks-" + v + "-linux-amd64.tar.gz",
		URL: "/v1/releases/" + v + "/artifacts/tailworks-" + v + "-linux-amd64.tar.gz", SHA256: strings.Repeat("a", 64), Downgrade: downgrade}
}

// TestSelfUpgradeRefusesDowngrade (#886, audit SD-04): an order for a
// release older than the one the host runs is refused unless mgmt marked it
// as a downgrade; a newer or equal release is fine; a host whose version is
// not a release version ("dev") never refuses. Suffixes are ignored, as in
// every other version comparison.
func TestSelfUpgradeRefusesDowngrade(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, running, ordered string
		downgrade, refused     bool
	}{
		{"older patch, not marked", "0.7.1", "0.7.0", false, true},
		{"older patch, marked as a downgrade", "0.7.1", "0.7.0", true, false},
		{"older minor", "0.8.0", "0.7.9", false, true},
		{"older major", "1.0.0", "0.9.9", false, true},
		{"newer patch", "0.7.1", "0.7.2", false, false},
		{"newer minor", "0.7.1", "0.8.0", false, false},
		{"same release", "0.7.1", "0.7.1", false, false},
		{"stamped build: suffix ignored, still older", "0.7.1-1a2b3c4d-dirty", "0.7.0", false, true},
		{"stamped build: suffix ignored, same release", "0.7.1-dev", "0.7.1", false, false},
		{"stamped build: a v prefix", "v0.7.1", "0.7.0", false, true},
		{"unstamped build never refuses", "dev", "0.0.1", false, false},
		{"no version never refuses", "", "0.0.1", false, false},
		{"not a version never refuses", "yesterday's", "0.0.1", false, false},
	} {
		e := downgradeRefusal(c.running, testUpgradeOrder(c.ordered, c.downgrade))
		if (e != nil) != c.refused {
			t.Errorf("%s: running %q, ordered %s (downgrade=%v): refusal %v, want refused=%v", c.name, c.running, c.ordered, c.downgrade, e, c.refused)
			continue
		}
		if e != nil && (e.Code != ErrDowngradeRefused || !strings.Contains(e.Detail, c.running) || !strings.Contains(e.Detail, "--downgrade")) {
			t.Errorf("%s: refusal %q %q: want code %s naming the running version and the --downgrade fix", c.name, e.Code, e.Detail, ErrDowngradeRefused)
		}
	}

	// Through the push handler. mgmt here has no artifacts, so an accepted
	// order fails at the download and nothing is installed or restarted.
	mg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":"not_found","message":"no such artifact"}`, 404)
	}))
	defer mg.Close()
	var restarts atomic.Int32
	newHost := func(running string) *Host {
		return &Host{
			cfg:  Config{DataDir: t.TempDir(), SelfUpgrade: true, InstallPrefix: t.TempDir(), Restart: func() { restarts.Add(1) }, Version: running},
			log:  slog.New(slog.DiscardHandler),
			mgmt: &mgmtapi.Client{Base: mg.URL},
		}
	}
	post := func(h *Host, o UpgradeOrder) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(o)
		rec := httptest.NewRecorder()
		h.upgradeHandler(rec, httptest.NewRequest("POST", "/v1/push/upgrade", bytes.NewReader(b)))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("response %d is not JSON: %s", rec.Code, rec.Body.String())
		}
		return rec, body
	}
	idle := func(h *Host) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			h.upg.mu.Lock()
			running := h.upg.running
			h.upg.mu.Unlock()
			if running == "" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("the accepted order did not finish (fail at the download) in time")
	}

	// Refused: a typed 409 with the catalog code, and nothing starts.
	h := newHost("0.7.1")
	rec, body := post(h, testUpgradeOrder("0.7.0", false))
	if rec.Code != 409 || body["code"] != ErrDowngradeRefused || rec.Header().Get(netd.HeaderError) != ErrDowngradeRefused {
		t.Fatalf("downgrade order: %d %s %v", rec.Code, rec.Header().Get(netd.HeaderError), body)
	}
	if msg, _ := body["message"].(string); !strings.Contains(msg, "0.7.1") || !strings.Contains(msg, "tw upgrade fleet 0.7.0 --downgrade") {
		t.Fatalf("refusal message %q: want the running version and the --downgrade fix", msg)
	}
	h.upg.mu.Lock()
	running := h.upg.running
	h.upg.mu.Unlock()
	if running != "" {
		t.Fatalf("a refused order started an install of %s", running)
	}

	// Marked as a downgrade: accepted (202, installing), then the download
	// fails against this mgmt and the host is idle again.
	rec, body = post(h, testUpgradeOrder("0.7.0", true))
	if rec.Code != 202 || body["installing"] != "0.7.0" {
		t.Fatalf("marked downgrade order: %d %v", rec.Code, body)
	}
	idle(h)

	// A newer release needs no mark.
	rec, body = post(h, testUpgradeOrder("0.7.2", false))
	if rec.Code != 202 || body["installing"] != "0.7.2" {
		t.Fatalf("upgrade order: %d %v", rec.Code, body)
	}
	idle(h)

	// An unstamped build (the default of go build and go test) refuses nothing.
	dev := newHost("dev")
	rec, body = post(dev, testUpgradeOrder("0.0.1", false))
	if rec.Code != 202 || body["installing"] != "0.0.1" {
		t.Fatalf("dev host, old order: %d %v", rec.Code, body)
	}
	idle(dev)

	// The order's version is checked before the downgrade guard: a
	// malformed order is a 400, not a 409 that names a version.
	rec, body = post(h, UpgradeOrder{Version: "0.7.0", Name: "tailworks-0.7.0-linux-amd64.tar.gz"})
	if rec.Code != 400 || body["code"] != "bad_request" {
		t.Fatalf("order without a sha256: %d %v", rec.Code, body)
	}
	if n := restarts.Load(); n != 0 {
		t.Fatalf("Restart called %d times", n)
	}
}
