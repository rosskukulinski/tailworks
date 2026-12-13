package netd_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// TestEndLingerWaitsForCloseUnderWay (#1111): EndLinger and Create return
// only once a killed object's node is closed, also when another caller is
// closing it already. hostd ends a linger outside its lock, and Create ends
// it again under the lock as the backstop. Had the second call returned
// while the first still closed the node, the new node would have started
// on the dir the old one still ran on, and the tombstone's end would then
// have removed the new node's state. The test holds the old node's close
// open for hold (tsnet's Close waits for open LocalAPI streams, and the
// test keeps one) while one goroutine ends the tombstone and another
// creates the ID again.
func TestEndLingerWaitsForCloseUnderWay(t *testing.T) {
	ctl := startControl(t)
	root := filepath.Join(newRundir(t), "state")
	reg, err := netd.New(netd.Config{ControlURL: ctl.URL, StateRoot: root, Keys: (&countingMint{}).source()})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	o, err := reg.Create("t", netd.ObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Kill(ctx, "t", netd.KillOptions{Reason: "undeployed", Tombstone: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if o.Server() == nil {
		t.Fatal("the killed node is not kept up by its tombstone")
	}
	lc, err := o.Server().LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	wctx, release := context.WithCancel(ctx)
	defer release()
	watch, err := lc.WatchIPNBus(wctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()

	type ret struct {
		who string
		at  time.Time
		n   *netd.Object
		err error
	}
	rets := make(chan ret, 2)
	go func() {
		reg.EndLinger("t")
		rets <- ret{who: "EndLinger", at: time.Now()}
	}()
	// EndLinger most likely starts the close: either order tests the same.
	time.Sleep(200 * time.Millisecond)
	go func() {
		n, err := reg.Create("t", netd.ObjectOptions{})
		rets <- ret{who: "Create", at: time.Now(), n: n, err: err}
	}()
	const hold = 2 * time.Second // under the 5 s tsnet's Close waits for LocalAPI streams
	time.Sleep(hold)
	released := time.Now()
	release()
	var n *netd.Object
	var early []string
	for range 2 {
		select {
		case r := <-rets:
			if r.at.Before(released) {
				early = append(early, r.who)
			}
			if r.who == "Create" {
				if r.err != nil {
					t.Fatal(r.err)
				}
				n = r.n
			}
		case <-time.After(time.Minute): // detects a failure only
			t.Fatal("EndLinger or Create did not return within a minute of the old node's close being let go")
		}
	}
	switch len(early) {
	case 2:
		t.Fatal("both returned while the test held the old node's close: this did not test a slow close (does tsnet's Close still wait for open LocalAPI streams?)")
	case 1:
		t.Fatalf("%s returned while the other call still closed the old node", early[0])
	}
	if n == nil || n == o {
		t.Fatal("Create did not make a new object")
	}
	if err := n.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "t")); err != nil {
		t.Fatalf("the new node's state dir is gone: %v", err)
	}
}
