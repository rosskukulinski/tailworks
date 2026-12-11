package mgmt

import (
	"context"
	"testing"
)

// A deployment's DO replication as its host reports it: only that host's
// report counts, and the latest wins. SQLite always; Postgres with
// TW_TEST_POSTGRES_DSN (make test-pg).
func TestStoreDOReplication(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		if err := s.CreateDeployment(ctx, Deployment{ID: "dp_r1", TenantID: "tn", Workload: "web", HostID: "h1", Epoch: 1, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		get := func() *DOReplication {
			t.Helper()
			r, err := s.DOReplication(ctx, "dp_r1")
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		if r := get(); r != nil {
			t.Fatalf("none reported: %+v", r)
		}
		for i, st := range []struct {
			host  string
			r     DOReplication
			state string
		}{
			{"h1", DOReplication{State: DOReplicated, Detail: "s3://b/tn/web/"}, DOReplicated},
			{"h1", DOReplication{State: DOBucketUnreachable, Detail: "renewal timed out"}, DOBucketUnreachable},
			{"h2", DOReplication{State: DOReplicated}, DOBucketUnreachable}, // not h2's deployment
			{"h1", DOReplication{State: DOReplicated, Detail: "s3://b/tn/web/"}, DOReplicated},
		} {
			if err := s.SetDOReplication(ctx, st.host, "dp_r1", st.r, int64(i)); err != nil {
				t.Fatal(err)
			}
			if r := get(); r == nil || r.State != st.state {
				t.Fatalf("step %d: %+v, want %s", i, r, st.state)
			}
		}
	})
}
