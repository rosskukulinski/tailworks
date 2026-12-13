//go:build linux

package devreap

import (
	"os"
	"strconv"
	"strings"
)

// cwds returns each pid's working directory (where readable). One that was
// removed reads "<path> (deleted)": its path still says whose it was.
func cwds(pids []int) map[int]string {
	out := map[int]string{}
	for _, p := range pids {
		if d, err := os.Readlink("/proc/" + strconv.Itoa(p) + "/cwd"); err == nil {
			out[p] = strings.TrimSuffix(d, " (deleted)")
		}
	}
	return out
}
