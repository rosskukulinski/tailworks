# fix-wire-format-followups

Fixes two findings of the wire-format fuzz harnesses (PR #1004).

## #999 oci.ParseRef accepts a registry host that is not a host

- `internal/oci/registry_host.go`: `ValidRegistry`, the distribution
  reference domain grammar (DNS-name labels or IPv4, or a bracketed IPv6
  literal, optional port).
- `ParseRef` refuses any other registry with
  `image reference %q: bad registry host %q`. `localhost`, `tw.local`,
  `localhost:5000`, `127.0.0.1:5000`, `[::1]:5000` and mixed-case hosts
  still parse; the round trip and `Normalize` idempotence hold.
- `TestParseRef`: the four saved inputs and further refused hosts (bad
  labels, empty or non-numeric or too long port, `?`, unclosed bracket),
  plus accepted IPv4, bare IPv6, mixed-case and port cases.
- `FuzzParseRef`: the host-grammar check is `t.Fatalf` in every mode.
- Operator-visible: a reference with such a registry was accepted before
  and is refused now (release note `changes/fix-wire-format-followups.md`).

## #1000 r2wire: Fold and Refs disagree on which index entries are readable

- `internal/r2wire/entry.go`: one `entry` struct (union of the fields
  both readers use) and `decodeEntry`, which both `Fold.Add` and
  `Refs.Add` call; the version and op checks (`ErrNewer`) live there once.
- A field of the wrong type inside an entry whose `v` is newer or whose
  op is unknown is `ErrNewer` (a newer entry may change a field's shape);
  otherwise a wrong type is a plain decode error. Unreadable `v`/`o`, or
  JSON that is not an object, is a plain error.
- `TestReadersAgree` (`internal/r2wire/entry_test.go`): the four saved
  inputs and more, fed to both readers, each with the expected verdict.
- `FuzzAdd`: both agreement checks are `t.Fatalf` in every mode.

Neither target was in `scripts/fuzz.sh`'s skip list, so nothing to remove
there.

## Commands run

```
$ go test -count=1 ./internal/oci/ ./internal/r2wire/
ok  	github.com/rosskukulinski/tailworks/internal/oci	0.068s
ok  	github.com/rosskukulinski/tailworks/internal/r2wire	0.117s

$ TW_FUZZ_STRICT=1 go test -count=1 -run '^Fuzz' ./internal/oci/ ./internal/r2wire/
ok  	github.com/rosskukulinski/tailworks/internal/oci	0.060s
ok  	github.com/rosskukulinski/tailworks/internal/r2wire	0.051s

$ TW_FUZZ_STRICT=1 go test -run '^FuzzParseRef$' -fuzz '^FuzzParseRef$' -fuzztime 30s ./internal/oci/
fuzz: elapsed: 30s, execs: 2015362 (81479/sec), new interesting: 41 (total: 303)
PASS
ok  	github.com/rosskukulinski/tailworks/internal/oci	30.565s

$ TW_FUZZ_STRICT=1 go test -run '^FuzzAdd$' -fuzz '^FuzzAdd$' -fuzztime 30s ./internal/r2wire/
fuzz: elapsed: 32s, execs: 2214191 (0/sec), new interesting: 46 (total: 754)
PASS
ok  	github.com/rosskukulinski/tailworks/internal/r2wire	31.844s

$ go test -count=1 ./hostd/... -run 'Image|OCI|Ref'
all ok (no failures)

$ go test -count=1 ./internal/registry/ ./mgmt/ -run 'Registry|Alias|R2|Ref'
ok  	github.com/rosskukulinski/tailworks/internal/registry	0.211s
ok  	github.com/rosskukulinski/tailworks/mgmt	7.039s

$ make changes-check
check-changes: ok (no upgrade-relevant paths changed)

$ make lint
check-secrets: ok   (exit 0)
```

## Not run

- Full `make test`: shared, loaded machine; the packages touched and
  their callers were run instead. CI runs it.
- `make e2e-compat` (suggested in #999): needs a tailnet.
