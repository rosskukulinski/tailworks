Last update: 2026-12-10 PT. #799: the fence is fast; the test's own reader was late under load. The test now judges replies by send time.

# flaky-fence-ws-799

## Finding

`TestFenceClosesOpenWebSockets` failed twice on 2026-12-10 in `make test`
on the mbp runner, with no failure text kept. Case 3 of the issue: the
close itself is fast, and only scheduling on a loaded runner made it look
late.

Measured with temporary timing logs in `closeNodes` (not committed):

| Load | Runs | Result | Worst abort after `closeNodes` starts | Worst close after the revoke |
| --- | --- | --- | --- | --- |
| mini, 36 `yes` hogs, before | 50 | 50 pass | n/a | 17 ms |
| mbp, 24 `yes` hogs, before | 50 | 50 pass | n/a | 18 ms |
| mini, alongside `go test -race ./hostd/... ./netd/... ./mgmt/...` + 12 hogs, before | 16 (cut short by a reboot) | 16 pass | 11 ms | 11 ms |
| mini, alongside `make test-go` + 18 hogs, before | 50 | 50 pass | 26 ms | 92 ms |

The flows abort within tens of ms, well under the 300 ms bound, even
under the heaviest load. The 0.56 ms in #671 was measured on a quieter
machine. Nothing serial is back.

What did depend on load was the test's reader. It stamped each echo with
`time.Now()` when `ws.Read` returned, so a reader descheduled for a few
hundred ms counted replies the fenced copy had sent before the revoke as
"late". `closedAt` has the same issue.

## Change (hostd/fencedrain_test.go only)

- Each echo is judged by when its message was sent: the writer records the
  send time before `Write`, and the reader looks it up by payload. A reply
  to a message sent more than 300 ms after the revoke is still a failure.
  That is the behaviour under test, and the bound is unchanged.
- The close bound goes from 1 s to 2 s, with a comment: `closedAt` is when
  the reader saw the reset. It still catches the #572 bug (a 3 s workerd
  drain).

## Note

With the #653 bug put back (serial kills), the test passed 20/20 under 18
hogs: closes landed 100–250 ms after the revoke, inside the 300 ms slack.
The 300 ms bound only caught that regression on a busier machine, before
this change too. Tightening it would trade that coverage for flakiness
from hostd's own scheduling (closes up to 92 ms under `make test-go`), so
it stays at 300 ms, as the issue asks.

## Tests

- After the change: `go test -race -run TestFenceClosesOpenWebSockets
  -count=50` under 18 hogs on mini: 50/50 pass (worst close 20.5 ms).
- After the change, on mbp alongside `make test-go` + 12 hogs (load 85–96
  on 12 cores): 50/50 pass (worst close 59 ms).
- `make lint`: pass.
- `make test`: `test-go` had one failure, `TestHostd/KillFailsFast`
  (a new request succeeded 1.15 s after a kill; same symptom as closed
  #94). It's not this test, and the `./hostd/` rerun passed. `test-js`: pass.
