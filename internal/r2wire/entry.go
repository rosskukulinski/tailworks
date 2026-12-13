package r2wire

import (
	"encoding/json"
	"errors"
	"fmt"
)

// entry is one index entry: the union of the fields Fold and Refs read.
// Both decode it with decodeEntry, so the two readers of one journal
// accept and refuse exactly the same entries (issue #1000): an entry
// either reader cannot read breaks the listing and the sweep alike.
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

// decodeEntry decodes one index entry. An entry with a newer v or an
// unknown op is an error wrapping ErrNewer, also when a field has a type
// this version does not read (a newer entry may change a field's shape);
// any other undecodable entry is a plain error.
func decodeEntry(data []byte) (entry, error) {
	var e entry
	err := json.Unmarshal(data, &e)
	var te *json.UnmarshalTypeError
	if err != nil && (!errors.As(err, &te) || te.Field == "" || te.Field == "v" || te.Field == "o") {
		// Not JSON, not an object, or v or o themselves unreadable:
		// nothing says the entry is from a newer tailworks.
		return e, fmt.Errorf("r2wire: entry: %w", err)
	}
	v := 1
	if e.V != nil {
		v = *e.V
	}
	if v > Version {
		return e, fmt.Errorf("%w: index entry v%d (this one reads up to v%d); upgrade tw-mgmt", ErrNewer, v, Version)
	}
	switch e.O {
	case "put", "del", "mpu", "part", "mpx":
	default:
		return e, fmt.Errorf("%w: unknown index entry op %q (v%d); upgrade tw-mgmt", ErrNewer, e.O, v)
	}
	if err != nil {
		return e, fmt.Errorf("r2wire: entry: %w", err)
	}
	return e, nil
}
