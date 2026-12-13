Last update: 2026-12-12 PT. Three mgmt findings from the December 2026 audit (security-mgmt): #880 path-parameter decoding unified between the gates, #881 per-caller share of the in-flight pool, #882 dead host branch removed. Gates below.

## What

- **#880 (H-pathdecode).** `roleGate`'s host binding for `/v1/hosts/{id}`
  split the decoded `r.URL.Path`, while `tenantGate` split
  `EscapedPath()` and unescaped the segment. `http.ServeMux` does the
  latter (it matches the escaped path and unescapes each wildcard's
  segment on its own), so for `GET /v1/hosts/h1%2Fx` the gate compared
  `h1` (its own id: pass) while the handler was given `h1/x` (404). Safe
  only because no host id can contain `/`.
- **#881 (H-inflight-fair).** The 256 in-flight slots for non-host callers
  were first come, first served: one tenant admin or MCP client keeping
  slow requests open (`notifications/test`, ~10 s) could hold them all and
  every other caller, the operator included, got 429.
- **#882.** An empty `if p.Kind == "host" {}` in the `CreateObject`
  handler.

## Change

- `mgmt/pathparams.go` (new): `pathParam(r, pattern, name)` reads the
  value the mux will bind to `{name}`: the escaped path's segment at the
  wildcard's position in the pattern, `url.PathUnescape`d (raw on error,
  as the mux). Both gates read through it.
- `mgmt/v1.go`: the host binding in `roleGate` uses `pathParam` and fails
  closed (`!ok ||`), echoing the id through `clipParam`; the dead
  `CreateObject` block is gone. `mgmt/tenantscope.go`: `tenantGate` uses
  `pathParam` (the `net/url` import goes).
- `mgmt/inflight_fair.go` (new): `inflightPool` hands out slots without
  waiting, bounded for everyone together (the old channel) and per caller
  key (a map under a mutex, entries dropped at zero). A caller at its
  share is refused `429 rate_limited` naming the caller; a full pool keeps
  its old message. `DefaultAPIInFlightShare = 4`: a caller's default share
  is the pool divided by 4 (64 of 256).
- `mgmt/ratelimit.go`: `APILimits.InFlightPerCaller` (0: pool / 4; < 0:
  off), `APILimiter.pool` replaces `gate`, `rateLimited` builds the 429
  `tooMany` writes, `Wrap` calls `acquire`/`release`. Hosts stay outside
  both bounds; the token buckets are unchanged.
- `cmd/tw-mgmt/main.go`: `-api-inflight-per-caller` (default 0).
- Docs: `docs/limits.md` (new row, cited constant), `docs/errors.md`
  (`rate_limited`), `docs/security-model.md`. `security/LEDGER.md`: the
  two rows fixed in place. `changes/fix-mgmt-gates-pool.md` (security,
  `config-default`: a single node with > 64 concurrent requests now sees
  429 for the excess).

Not changed: `TailnetHandler`'s `registerOrProbe` test also reads
`r.URL.Path`, but as a route check that fails closed (an encoded `/` makes
the request *not* a registration), not as a parameter read. #970 (enforce
every spec pattern at runtime) is untouched.

## Tests

- `mgmt.TestGatePathParamsDecodeOnce` (new, `mgmt/pathparams_test.go`):
  over `TailnetHandler` with a bound host and a tenant admin, through the
  spec validator (`expectSpecErr` for the on-purpose violations). Pins the
  plain shape (own record 200, another host 403 "may not act as host h2",
  which no test pinned before) and four encoded shapes (`h1%2Fx`,
  `h1%2Fx/assignments`, `h1%2F..%2Fh2`, `h1%2fx`), each 403 naming the
  whole segment; the tenant gate refuses `<tn>%2Fx` and `<tn>%2Fx/usage`
  the same way. **Before the fix:** `GET /v1/hosts/h1%2Fx as 100.64.0.1:1:
  got 404 not_found, want 403 forbidden`.
- `mgmt.TestPathParam` (new): twelve shapes, each also served by a real
  `http.ServeMux` to check `pathParam` reads what `r.PathValue` binds.
- `mgmt.TestAPIInFlightPerCaller` (new, `mgmt/ratelimit_test.go`): a pool
  of 8 (share 2): alice's third request 429 naming her node while bob gets
  a slot and his own share; four callers fill the pool and a fifth is
  refused by the pool ("maximum of 8"); a host is served; after draining,
  alice has her share again. Then an explicit share of 1, `-1` (one caller
  holds the whole pool, the pre-#881 behaviour), a share with no pool
  bound, and the defaults (64 of 256; `InFlight: -1` alone means no pool).
  Deterministic: held requests signal through a WaitGroup and block on a
  channel, no sleeps. **Before the fix:** `status 204, want 429`.

## Gates

```
$ go test -count=1 -run 'TestGatePathParamsDecodeOnce|TestAPIInFlightPerCaller' ./mgmt/   # before the fix
--- FAIL: TestAPIInFlightPerCaller (0.00s)
    ratelimit_test.go:244: status 204, want 429:
--- FAIL: TestGatePathParamsDecodeOnce (0.17s)
    pathparams_test.go:74: GET /v1/hosts/h1%2Fx as 100.64.0.1:1: got 404 map[code:not_found ...], want 403 forbidden

$ go test -count=1 ./mgmt/...
ok  	github.com/rosskukulinski/tailworks/mgmt	17.867s
ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.391s
ok  	github.com/rosskukulinski/tailworks/mgmt/ui	0.402s

$ go test -count=1 -run TestLimitsDocCitations ./docs/
ok  	github.com/rosskukulinski/tailworks/docs	0.167s

$ sh scripts/check-changes.sh
check-changes: ok (no upgrade-relevant paths changed)

$ make lint   # exit 0
go vet -tags e2edataplane ./e2e/dataplane/...
go vet -tags 'e2edataplane e2edataplanevm' ./e2e/dataplane/...
GOOS=linux go vet -tags 'e2edataplane e2edataplanevm' ./e2e/dataplane/...
go vet -tags e2equeues ./e2e/queues/...
go vet -tags e2eobs ./e2e/observability/...
go vet -tags e2emultimgmt ./e2e/multimgmt/...
check-secrets: ok
```

Not run: the full `make test` (CI runs it on the PR; eight branches were
building on this machine). `make test-pg`: no store or migration change.
`make e2e-multimgmt`: not warranted; the in-flight pool is per replica
and nothing every replica shares (leases, mints, reaper, throttles, kills,
audit) changed.
