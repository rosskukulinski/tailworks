# demo-bounded-wait-736

Issue #736: `make demo-test` failed at step 5. The cause (tailscale.com
v1.107.0-pre breaking stock client → node handshakes on Headscale) was
fixed by #737. This branch does the rest: `scripts/demo.sh`'s `wait_for`
now fails in bounded time.

## Change

- `wait_for`: each try is `curl -m 30 --connect-timeout 10`, the whole wait
  180 s (it was 60 tries of a 60 s curl, about an hour on a dead
  connection). The failure quotes the last answer instead of calling again.
- `call_raw` takes extra curl options; `call` is unchanged (one 60 s try).
- Visible output on success is unchanged.

## Findings

- In a healthy run the first step-5 try can stall in connect (seen once at
  30 s, once at 10 s) while the path to a new node comes up; the next try
  answers in 1–2 s. The connect timeout makes healthy runs faster
  (demo-test 2:48 → 1:58 on mini).

## Tests

- `make demo-test` (capped at 30 min): PASS twice (2:48, then 1:58 after the
  connect timeout).
- Dead connection (temporary, not committed: `DEMO_CALL` with
  `--connect-to ::100.64.99.99:80` against the demo Headscale): `demo.sh`
  failed after 199 s with `after 180 s the lookup_order call still does not
  answer "ok":true: curl: (28) Connection timed out after 10003 milliseconds`.
- `make lint`, `make test`: pass.
