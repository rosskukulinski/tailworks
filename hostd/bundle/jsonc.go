package bundle

// hostd's JSONC reader (#922). tailworks.jsonc and wrangler.jsonc are JSONC:
// JSON with // and /* */ comments and trailing commas. tailworks reads them
// in three places, the CLI (schema.CheckTw, the wrangler config reader),
// mgmt (its bundle readers) and hostd (Parse, on every host the workload is
// placed on), and all three parse with hujson, so one document means one
// thing everywhere. hostd had its own stripper until the December 2026
// audit (FZ-02): it accepted a leading comma ("[,]", "{,}") and a //
// comment at the end of the file without a newline, which hujson refuses,
// so mgmt could refuse a bundle hostd would have run.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/tailscale/hujson"
)

// MaxJSONC bounds a JSONC config file (wrangler.jsonc, tailworks.jsonc).
// hujson parses into a syntax tree of about 200 bytes per value, so a
// hostile file of "1,1,1,…" costs some 200 times its size in memory; the
// cap keeps that under about 200 MiB, and is sixty times the largest
// config seen in the wild (17 KB, among 871 upstream Workers projects).
const MaxJSONC = 1 << 20

// maxJSONCBrackets bounds the '[' and '{' bytes in a document, and with
// them its nesting depth, which can't exceed them. hujson's parser recurses
// once per level, about 1 KiB of stack each, and a goroutine whose stack
// passes 1 GiB kills the process (a fatal error, not a panic): a config of
// a million '[' would take hostd down, where encoding/json stops at depth
// 10000. 100k brackets keep the parse under about 130 MiB of stack and are
// far beyond a real config, which has one per array or object.
const maxJSONCBrackets = 100_000

// UnmarshalJSONC decodes the JSONC document b into v: StandardJSON, then
// encoding/json.
func UnmarshalJSONC(b []byte, v any) error {
	std, err := StandardJSON(b)
	if err != nil {
		return err
	}
	return json.Unmarshal(std, v)
}

// StandardJSON returns the JSONC document b as standard JSON (RFC 8259):
// comments and trailing commas become spaces, so lines, columns and byte
// offsets are those of b. b is not modified. A document that is not JSONC
// gets hujson's error, which names the line and column ("hujson: line 3,
// column 5: invalid character ',' at start of value"), with a hint for the
// one lenience of the old stripper a config may have relied on. A document
// over MaxJSONC or maxJSONCBrackets is refused before it is parsed.
func StandardJSON(b []byte) ([]byte, error) {
	if len(b) > MaxJSONC {
		return nil, fmt.Errorf("%d bytes: a JSONC config file is at most %d KiB", len(b), MaxJSONC>>10)
	}
	if n := bytes.Count(b, []byte("[")) + bytes.Count(b, []byte("{")); n > maxJSONCBrackets {
		return nil, fmt.Errorf("%d '[' and '{' characters (at most %d): nested too deeply for a config file", n, maxJSONCBrackets)
	}
	// Standardize writes into its argument (comment bytes become spaces);
	// b is the file as shipped in the bundle, so give it a copy.
	std, err := hujson.Standardize(append([]byte(nil), b...))
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// If a newline is all that was missing, a // comment on the
			// last line ran into the end of the file. (The full slice
			// expression makes append copy rather than write past b.)
			if _, err2 := hujson.Parse(append(b[:len(b):len(b)], '\n')); err2 == nil {
				return nil, fmt.Errorf("%w (a // comment on the last line needs a newline after it)", err)
			}
		}
		return nil, err
	}
	return std, nil
}
