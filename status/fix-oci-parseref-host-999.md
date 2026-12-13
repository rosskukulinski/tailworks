Last update: 2026-12-12 20:40 PT. oci.ParseRef refuses a registry host outside the distribution grammar (#999).

# fix-oci-parseref-host-999

## What changed

- `internal/oci/host.go` (new): `ValidRegistry` and the distribution
  reference grammar's domain (`host [':' port]`: DNS-name labels of
  `[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?`, which covers IPv4, or a
  bracketed IPv6 literal; port of 1 to 5 digits).
- `internal/oci/oci.go`: `ParseRef` checks an explicit registry with it and
  fails with `image reference %q: bad registry host %q`. The implicit
  `docker.io` path is unchanged.
- `internal/oci/fuzz_oci_test.go`: `FuzzParseRef`'s host-grammar check is
  `t.Fatalf` now, not `miss`.
- `internal/oci/oci_test.go`: `TestParseRef` refuses `a b.c/x`, `.com/x`,
  `a_b-c.d/x`, `ghcr.io#evil/x` (plus a non-numeric port, an unclosed IPv6
  literal and a label ending in `-`), and accepts `127.0.0.1:5000` and a
  mixed-case host alongside the existing `tw.local`, `localhost:5000` and
  `[::1]:5000` cases.
- `changes/fix-oci-parseref-host-999.md`: release note (kind fix).

## Tests

- `TW_FUZZ_STRICT=1 go test -run '^FuzzParseRef$|TestParseRef' -v ./internal/oci/`: PASS (all seeds and the 4 saved inputs).
- `TW_FUZZ_STRICT=1 go test ./internal/oci/ ./internal/registry/ ./mgmt/ -run 'Ref|Registry|Alias|Normalize'`: ok.
- `go test -run '^$' -fuzz=FuzzParseRef -fuzztime=30s ./internal/oci/`: PASS (1.8M execs, no failure).
- `go vet ./internal/oci/` and `GOOS=linux go vet ./internal/oci/`: ok.
- `make changes-check`: ok.
- `make lint test`: could not run to completion locally. The machine's
  data volume ran out of space (ENOSPC in the Go build cache and the
  linker) partway through, so every later compile failed. Relying on CI
  (`make lint test`) for the full run.
- Skipped: `make e2e-compat` (needs a tailnet and credentials).
