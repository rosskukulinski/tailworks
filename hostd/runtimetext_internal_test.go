package hostd

import (
	"strings"
	"testing"
	"unicode"
)

// TestRuntimeRefusalText: a refusal quotes the runtime's answer redacted,
// with no control or bidi characters, and clipped to runtimeTextMax runes.
func TestRuntimeRefusalText(t *testing.T) {
	body := "boom\x1b[31m\r\nforged: line\u202eevil " + strings.Repeat("x", 4<<10)
	got := runtimeRefusal("cron run", 500, []byte(body)).Error()
	if !strings.HasPrefix(got, "platform refused the cron run: 500 boom?[31m??forged: line?evil ") {
		t.Fatalf("got %.120q", got)
	}
	for _, r := range got {
		if !unicode.IsPrint(r) {
			t.Fatalf("unprintable %U in %.120q", r, got)
		}
	}
	quoted := strings.TrimPrefix(got, "platform refused the cron run: 500 ")
	if n := len([]rune(quoted)); n != runtimeTextMax+1 || !strings.HasSuffix(quoted, "…") {
		t.Fatalf("quoted %d runes (want %d and an ellipsis)", n, runtimeTextMax+1)
	}
}
