package r2wire

import (
	"encoding/json"
	"fmt"
)

// Refs replays index entries, in journal order, into the blobs the index
// names (live objects' blobs and the parts of unfinished multipart
// uploads), as store-r2.js's apply does, for the R2 sweep
// (POST …/stores/r2/{name}/referenced). Only blob IDs in Want are held,
// so a fold's memory is that of its question, not of the bucket.
type Refs struct {
	Want map[string]bool

	objects map[string][]string         // key → its wanted blobs
	parts   map[string]map[int64]string // upload → part number → wanted blob
}

type refEntry struct {
	V   *int   `json:"v"`
	O   string `json:"o"`
	K   string `json:"k"`
	ID  string `json:"id"`
	N   int64  `json:"n"`
	Up  string `json:"up"`
	Blb string `json:"blob"`
	Row struct {
		Blobs []struct {
			ID string `json:"id"`
		} `json:"blobs"`
	} `json:"row"`
}

// Add applies one entry. An entry with a newer v or an unknown op is an
// error wrapping ErrNewer, as in Fold: skipping it could miss a blob.
func (f *Refs) Add(data []byte) error {
	var e refEntry
	if err := json.Unmarshal(data, &e); err != nil {
		return fmt.Errorf("r2wire: entry: %w", err)
	}
	v := 1
	if e.V != nil {
		v = *e.V
	}
	if v > Version {
		return fmt.Errorf("%w: index entry v%d (this one reads up to v%d); upgrade tw-mgmt", ErrNewer, v, Version)
	}
	if f.objects == nil {
		f.objects = map[string][]string{}
		f.parts = map[string]map[int64]string{}
	}
	switch e.O {
	case "put":
		var ids []string
		for _, b := range e.Row.Blobs {
			if f.Want[b.ID] {
				ids = append(ids, b.ID)
			}
		}
		if ids != nil {
			f.objects[e.K] = ids
		} else {
			delete(f.objects, e.K)
		}
		if e.Up != "" {
			delete(f.parts, e.Up)
		}
	case "del":
		delete(f.objects, e.K)
	case "mpu":
	case "part":
		ps := f.parts[e.ID]
		if !f.Want[e.Blb] {
			delete(ps, e.N)
			break
		}
		if ps == nil {
			ps = map[int64]string{}
			f.parts[e.ID] = ps
		}
		ps[e.N] = e.Blb
	case "mpx":
		delete(f.parts, e.ID)
	default:
		return fmt.Errorf("%w: unknown index entry op %q (v%d); upgrade tw-mgmt", ErrNewer, e.O, v)
	}
	return nil
}

// Referenced is the set of wanted blob IDs the index names.
func (f *Refs) Referenced() map[string]bool {
	out := map[string]bool{}
	for _, ids := range f.objects {
		for _, id := range ids {
			out[id] = true
		}
	}
	for _, ps := range f.parts {
		for _, id := range ps {
			out[id] = true
		}
	}
	return out
}
