package kvwire

import (
	"strings"
	"testing"
)

// TestCheckEntry (issue #998): CheckEntry accepts what the writers write
// and refuses, with Decode's error, what is not a v1 entry and, naming the
// part, an entry whose key or metadata the writer's checks refuse.
func TestCheckEntry(t *testing.T) {
	for _, ok := range [][]byte{
		Encode(Header{Key: "k"}, []byte("v")),
		Encode(Header{Key: "a/b c", Expiration: 7, Metadata: `{"a":1}`}, nil),
		Encode(Header{Key: "gone", Delete: true}, nil),
		Encode(Header{Key: strings.Repeat("k", MaxKeyBytes)}, nil),
	} {
		if err := CheckEntry(ok); err != nil {
			t.Errorf("CheckEntry(%x) = %v", ok, err)
		}
	}
	for _, c := range []struct {
		data []byte
		want string
	}{
		{nil, "kvwire: not a v1 KV entry"},
		{[]byte("hello"), "kvwire: entry v104 was written by a newer tailworks (this one reads v1); upgrade tw"},
		{[]byte{1, 0, 0}, "kvwire: not a v1 KV entry"},
		{[]byte{1, 0, 0, 0, 9, '{'}, "kvwire: truncated KV entry"},
		{Encode(Header{Key: ""}, []byte("unnameable")), "kvwire: key: key names must not be empty"},
		{[]byte("\x01\x00\x00\x00\x02{}"), "kvwire: key: key names must not be empty"}, // no "k" at all: the saved fuzz input
		{Encode(Header{Key: "."}, nil), `kvwire: key: illegal key name "."`},
		{Encode(Header{Key: ".."}, nil), `kvwire: key: illegal key name ".."`},
		{Encode(Header{Key: strings.Repeat("k", MaxKeyBytes+1)}, nil), "kvwire: key: UTF-8 encoded length of 513 exceeds key length limit of 512"},
		{Encode(Header{Key: "k", Metadata: "{"}, nil), "kvwire: metadata: metadata must be JSON"},
		{Encode(Header{Key: "k", Metadata: `"` + strings.Repeat("m", MaxMetadataBytes) + `"`}, nil), "kvwire: metadata: metadata length of 1026 exceeds limit of 1024"},
		{Encode(Header{Key: "", Delete: true}, nil), "kvwire: key: key names must not be empty"},
	} {
		if err := CheckEntry(c.data); err == nil || err.Error() != c.want {
			t.Errorf("CheckEntry(%x) = %v, want %q", c.data, err, c.want)
		}
	}
}

// TestFoldSkipsUnreadable (issue #998): a journal holding entries whose
// key or metadata the writer's checks refuse still folds to its good keys.
// Such an entry is counted and not applied (its put is not a live item,
// its delete deletes nothing), so no API call can list a key none can
// name. An entry that is not a v1 entry still fails the fold.
func TestFoldSkipsUnreadable(t *testing.T) {
	good := [][]byte{
		Encode(Header{Key: "a"}, []byte("1")),
		Encode(Header{Key: "b", Metadata: `{"m":1}`}, []byte("2")),
	}
	items, unreadable, err := Fold(good, 0)
	if err != nil || unreadable != 0 || len(items) != 2 {
		t.Fatalf("good journal: %v %d %v", items, unreadable, err)
	}

	// One bad entry among good ones: the good keys, and a count of 1.
	j := [][]byte{good[0], Encode(Header{Key: ""}, []byte("unnameable")), good[1]}
	items, unreadable, err = Fold(j, 0)
	if err != nil || unreadable != 1 || len(items) != 2 || string(items["a"].Value) != "1" || string(items["b"].Value) != "2" {
		t.Fatalf("one bad entry: %v %d %v", items, unreadable, err)
	}
	if _, ok := items[""]; ok {
		t.Fatal("the unnameable key is a live item")
	}

	// Every kind of bad entry, after the good ones: none applied, all
	// counted. The bad put and the bad delete of "a" and "b" leave them as
	// they were.
	bad := [][]byte{
		[]byte("\x01\x00\x00\x00\x02{}"),
		Encode(Header{Key: "."}, []byte("dot")),
		Encode(Header{Key: ".."}, []byte("dotdot")),
		Encode(Header{Key: strings.Repeat("k", MaxKeyBytes+1)}, nil),
		Encode(Header{Key: "a", Metadata: "{"}, []byte("9")),
		Encode(Header{Key: "b", Delete: true, Metadata: `"` + strings.Repeat("m", MaxMetadataBytes) + `"`}, nil),
		Encode(Header{Key: "", Delete: true}, nil),
	}
	items, unreadable, err = Fold(append(append([][]byte{}, good...), bad...), 0)
	if err != nil || unreadable != len(bad) || len(items) != 2 || string(items["a"].Value) != "1" || string(items["b"].Value) != "2" {
		t.Fatalf("%d bad entries: %v %d %v", len(bad), items, unreadable, err)
	}
	// A bad put before the good one: the good one is the live item.
	if items, unreadable, err = Fold(append([][]byte{bad[4]}, good...), 0); err != nil || unreadable != 1 || string(items["a"].Value) != "1" {
		t.Fatalf("bad put before the good one: %v %d %v", items, unreadable, err)
	}
	// Not a v1 entry: the fold fails, as before.
	if _, _, err := Fold([][]byte{good[0], []byte("hello")}, 0); err == nil {
		t.Fatal("a non-entry folded")
	}
}
