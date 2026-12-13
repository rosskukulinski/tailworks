package obs

import (
	"strconv"
	"strings"
)

// seriesKey is the map key of a label set. Each value is length-prefixed
// ("<len>:<value>"), so the key is injective: label values may contain any
// byte, NUL included (a tail event's outcome can), and two distinct label
// sets never share a series. A key always starts with a digit, so it can't
// equal the overflow key.
func seriesKey(labels []string) string {
	var b strings.Builder
	for _, l := range labels {
		b.WriteString(strconv.Itoa(len(l)))
		b.WriteByte(':')
		b.WriteString(l)
	}
	return b.String()
}
