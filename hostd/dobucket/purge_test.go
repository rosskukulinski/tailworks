package dobucket

import (
	"context"
	"fmt"
	"net/http/httptest"
	"net/url"
	"sort"
	"testing"
)

// TestDeleteScope: a forgotten workload's keys go, and nothing else
// (another workload whose name starts the same, another tenant's).
func TestDeleteScope(t *testing.T) {
	t.Parallel()
	for _, gcs := range []bool{false, true} {
		f := &checkFake{gcs: gcs, objs: map[string]string{}, gens: map[string]int64{}}
		for _, k := range []string{"tw/t1/app/a", "tw/t1/app/do/b", "tw/t1/app-2/c", "tw/t2/app/d", "other/t1/app/e"} {
			f.write(k, "x")
		}
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		u, _ := url.Parse(srv.URL)
		c := &Config{Bucket: "bkt", Prefix: "tw/", Region: "us-east-1", Endpoint: u, GCS: gcs,
			getenv: func(k string) string {
				return map[string]string{"AWS_ACCESS_KEY_ID": "AK", "AWS_SECRET_ACCESS_KEY": "SK"}[k]
			}}
		n, err := c.DeleteScope(context.Background(), "t1", "app")
		if err != nil || n != 2 {
			t.Fatalf("gcs=%v: DeleteScope: %d %v", gcs, n, err)
		}
		var left []string
		for k := range f.objs {
			left = append(left, k)
		}
		sort.Strings(left)
		if want := "[other/t1/app/e tw/t1/app-2/c tw/t2/app/d]"; fmt.Sprint(left) != want {
			t.Fatalf("gcs=%v: left %v", gcs, left)
		}
		if _, err := c.DeleteScope(context.Background(), "t1", "../x"); err == nil {
			t.Fatal("an unsafe workload name was accepted")
		}
	}
}
