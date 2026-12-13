package main

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// devSmokeText renders tw dev --once's smoke result for the text output as
// one line of JSON (#874), the shape the request answered with, instead of
// Go's map[...] formatting. HTML isn't escaped, so a page body stays legible.
func devSmokeText(m map[string]any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return fmt.Sprint(m)
	}
	return string(bytes.TrimSpace(b.Bytes()))
}
