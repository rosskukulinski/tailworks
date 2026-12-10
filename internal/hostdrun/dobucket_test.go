package hostdrun

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
)

// A host with a bucket that ignores conditional writes doesn't start,
// whether it is tw-hostd or the host inside a single-process tw up: both
// go through New.
func TestNewRefusesUnsupportedDOBucket(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"same"`) // every write succeeds, conditions or not
	}))
	defer srv.Close()
	cf := filepath.Join(t.TempDir(), "do.env")
	os.WriteFile(cf, []byte("AWS_ACCESS_KEY_ID=k\nAWS_SECRET_ACCESS_KEY=s\n"), 0o600)
	f := dobucket.Flags{Bucket: "s3://bkt/tw", Endpoint: srv.URL, Credentials: cf, TimeDivisor: 1}
	b, err := f.Open(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	_, err = New(context.Background(), Options{PortMapping: true, DOBucket: b, Log: slog.New(slog.DiscardHandler)})
	if err == nil || !strings.Contains(err.Error(), "ignores If-None-Match") {
		t.Fatalf("New = %v, want it refused before starting anything", err)
	}
	// A bucket that doesn't answer only warns.
	srv.Close()
	if err := checkDOBucket(context.Background(), b, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("unreachable bucket: %v, want a warning only", err)
	}
	if err := checkDOBucket(context.Background(), nil, nil); err != nil {
		t.Fatal(err)
	}
}
