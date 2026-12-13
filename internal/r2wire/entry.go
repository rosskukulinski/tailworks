package r2wire

import (
	"encoding/json"
	"fmt"
)

// entry is one index entry, with the union of the fields Fold and Refs
// read. Both decode it with decodeEntry, so the two readers of one journal
// agree on which entries are readable and which are from a newer tailworks
// (#1000).
type entry struct {
	V   *int   `json:"v"`
	O   string `json:"o"`
	K   string `json:"k"`
	ID  string `json:"id"`
	N   int64  `json:"n"`
	Up  string `json:"up"`
	Blb string `json:"blob"`
	Row struct {
		Version  string            `json:"version"`
		Size     int64             `json:"size"`
		ETag     string            `json:"etag"`
		Uploaded int64             `json:"uploaded"`
		HTTP     map[string]string `json:"http"`
		Blobs    []struct {
			ID string `json:"id"`
		} `json:"blobs"`
	} `json:"row"`
}

// decodeEntry decodes one entry. An entry with a newer v or an unknown op
// is an error wrapping ErrNewer; anything else unreadable is a plain error.
func decodeEntry(data []byte) (entry, error) {
	var e entry
	if err := json.Unmarshal(data, &e); err != nil {
		return entry{}, fmt.Errorf("r2wire: entry: %w", err)
	}
	v := 1
	if e.V != nil {
		v = *e.V
	}
	if v > Version {
		return entry{}, fmt.Errorf("%w: index entry v%d (this one reads up to v%d); upgrade tw-mgmt", ErrNewer, v, Version)
	}
	switch e.O {
	case "put", "del", "mpu", "part", "mpx":
	default:
		return entry{}, fmt.Errorf("%w: unknown index entry op %q (v%d); upgrade tw-mgmt", ErrNewer, e.O, v)
	}
	return e, nil
}
