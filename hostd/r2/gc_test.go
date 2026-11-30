package r2_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/r2"
)

// memBackend records deletes (and can fail them).
type memBackend struct {
	mu      sync.Mutex
	deleted []string
	at      []time.Time
	fail    int // fail this many deletes first
}

func (m *memBackend) Put(context.Context, string, io.Reader, int64) error { return nil }
func (m *memBackend) Get(context.Context, string, int64, int64) (io.ReadCloser, error) {
	return nil, r2.ErrNotFound
}
func (m *memBackend) String() string { return "mem" }
func (m *memBackend) Delete(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail > 0 {
		m.fail--
		return errors.New("backend down")
	}
	m.deleted = append(m.deleted, name)
	m.at = append(m.at, time.Now())
	return nil
}
func (m *memBackend) got() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.deleted)
}
func (m *memBackend) times() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.at)
}

// TestDeferredGrace: a delete happens exactly Grace after it is asked
// for, never sooner, in the order asked (#666: a get that read the index
// before the overwrite still finds its blob).
func TestDeferredGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		be := &memBackend{}
		d := r2.NewDeferred(be, 10*time.Minute, "", nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go d.Run(ctx)
		start := time.Now()
		d.Delete("a")
		time.Sleep(time.Minute)
		d.Delete("b")
		time.Sleep(10*time.Minute - time.Minute - time.Nanosecond)
		synctest.Wait()
		if got := be.got(); len(got) != 0 {
			t.Fatalf("deleted before the grace: %v", got)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if got := be.got(); !slices.Equal(got, []string{"a"}) || !be.times()[0].Equal(start.Add(10*time.Minute)) {
			t.Fatalf("at the grace: %v at %v", got, be.times())
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := be.got(); !slices.Equal(got, []string{"a", "b"}) || d.Pending() != 0 {
			t.Fatalf("after b's grace: %v, %d pending", got, d.Pending())
		}
	})
}

// TestDeferredRetries: a failing delete is tried again a grace later,
// up to three times in all.
func TestDeferredRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		be := &memBackend{fail: 2}
		d := r2.NewDeferred(be, time.Minute, "", nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go d.Run(ctx)
		start := time.Now()
		d.Delete("a")
		time.Sleep(3*time.Minute + time.Second)
		synctest.Wait()
		if got := be.got(); !slices.Equal(got, []string{"a"}) || !be.times()[0].Equal(start.Add(3*time.Minute)) {
			t.Fatalf("after two failures: %v at %v", got, be.times())
		}
		be.mu.Lock()
		be.fail = 3
		be.mu.Unlock()
		d.Delete("b")
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := be.got(); len(got) != 1 || d.Pending() != 0 {
			t.Fatalf("a delete failing three times is dropped: %v, %d pending", got, d.Pending())
		}
	})
}

// TestDeferredRestart: the queue is kept in its file, so deletes queued
// before a stop happen after the next start, when they were due; none
// is done twice or dropped, and the file shrinks as the queue drains.
func TestDeferredRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r2-gc.queue")
	synctest.Test(t, func(t *testing.T) {
		be := &memBackend{}
		d := r2.NewDeferred(be, 10*time.Minute, path, nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { d.Run(ctx); close(done) }()
		start := time.Now()
		d.Delete("a")
		time.Sleep(time.Minute)
		d.Delete("b")
		time.Sleep(9*time.Minute + 30*time.Second) // a is due and goes; b waits
		synctest.Wait()
		cancel()
		<-done
		if got := be.got(); !slices.Equal(got, []string{"a"}) {
			t.Fatalf("before the stop: %v", got)
		}

		be2 := &memBackend{}
		d2 := r2.NewDeferred(be2, 10*time.Minute, path, nil)
		if d2.Pending() != 1 {
			t.Fatalf("after a restart: %d pending, want 1 (b)", d2.Pending())
		}
		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		go d2.Run(ctx2)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if got := be2.got(); !slices.Equal(got, []string{"b"}) || !be2.times()[0].Equal(start.Add(11*time.Minute)) {
			t.Fatalf("after the restart: %v at %v, want b at its due time", got, be2.times())
		}
	})
	// A torn last line is skipped.
	os.WriteFile(path, []byte("123 t/x/w/y/b/z/0123\n45"), 0o600)
	if d := r2.NewDeferred(&memBackend{}, time.Minute, path, nil); d.Pending() != 1 {
		t.Fatalf("torn file: %d pending, want 1", d.Pending())
	}
}

// TestFSSweep: the sweep asks about blobs older than the minimum age,
// hands the unreferenced ones to del, skips a bucket mgmt can't answer
// for, leaves young blobs, and removes old abandoned partial writes.
func TestFSSweep(t *testing.T) {
	root := t.TempDir()
	f := &r2.FS{Root: root}
	ctx := context.Background()
	now := time.Now()
	put := func(tenant, wl, bucket string, age time.Duration) string {
		id := r2.NewID()
		n, err := r2.Name(tenant, wl, bucket, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Put(ctx, n, bytes.NewReader([]byte("x")), 1); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, filepath.FromSlash(n))
		os.Chtimes(p, now.Add(-age), now.Add(-age))
		return id
	}
	live := put("tn1", "app", "photos", 2*time.Hour)
	dead := put("tn1", "app", "photos", 2*time.Hour)
	young := put("tn1", "app", "photos", time.Minute)
	put("tn1", "app", "broken", 2*time.Hour)
	gone := put("tn2", "other", "b", 2*time.Hour)
	tmp := filepath.Join(root, "t", "tn1", "w", "app", "b", "photos", ".put-123")
	os.WriteFile(tmp, []byte("partial"), 0o600)
	os.Chtimes(tmp, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	os.MkdirAll(filepath.Join(root, "t", "..bad", "w", "x", "b", "y"), 0o700)

	var asked []string
	refs := func(_ context.Context, tenant, wl, bucket string, ids []string) ([]string, error) {
		asked = append(asked, tenant+"/"+wl+"/"+bucket+":"+strings.Join(ids, ","))
		switch bucket {
		case "broken":
			return nil, errors.New("mgmt down")
		case "photos":
			return []string{live}, nil
		}
		return []string{}, nil
	}
	var swept []string
	st := f.Sweep(ctx, now, time.Hour, refs, func(n string) { swept = append(swept, n) }, nil)
	slices.Sort(swept)
	want := []string{"t/tn1/w/app/b/photos/" + dead, "t/tn2/w/other/b/b/" + gone}
	slices.Sort(want)
	if !slices.Equal(swept, want) {
		t.Fatalf("swept %v, want %v (asked %v)", swept, want, asked)
	}
	for _, a := range asked {
		if strings.Contains(a, young) {
			t.Fatalf("asked about a young blob: %v", asked)
		}
	}
	if st.Buckets != 3 || st.Old != 4 || st.Swept != 2 || st.Temp != 1 || st.Unsure != 1 || st.Recently != 1 {
		t.Fatalf("stats %+v", st)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("old partial write still there: %v", err)
	}
}
