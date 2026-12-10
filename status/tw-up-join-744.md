Last update: 2026-12-10 08:00 PT. `tw up --join <file>` (#744): add a host with tw up instead of tw-hostd.

## What's built

- `tw up --join <file>` (cmd/tw/up_join.go): the supervisor runs only the host agent (the
  `--separate-host` tw-hostd child, no tw-mgmt) with `-join-token-file` and the join file's
  host ID, mgmt URL, control URL and key-tags-only. No OAuth client or Headscale key is read
  or asked for. tw.json records `"mode": "joined"` (+ `joinMgmtURL`, `joinKeyTagsOnly`);
  a plain `tw up` restarts the same host. The join file is copied to `<state>/hostd/join.env`
  (0600) and the original removed once the host is up. `--service` follows tw up's rule.
- Refusals: control-plane state dir or linked dir, already-joined dir (`state_conflict`);
  control-plane flags given with a non-default value (`bad_request` naming the flag;
  `--apply-policy=false` from tw upgrade's restart passes); `--host-id` other than the file's;
  missing / unreadable / incomplete join file (`bad_request`, fix `tw host add`).
- `tw status` / `tw doctor` (cmd/tw/up_join_status.go): host joined to `<mgmt>`, host agent health,
  no missing-mgmt error; JSON `joinedTo`. `tw logs --component hostd`, `tw down`, `tw upgrade`
  (health gate = supervisor + host agent answering) work. Commands needing mgmt fail with the new
  `joined_host` code (docs/errors.md).
- `tw host add` prints `tw up --join <file>` ("install tw there first"); systemd line dropped.
  docs/hosts.md, docs/INSTALL.md, docs/cli.md, schema (`joinedTo`), changes fragment.

## Tests (2026-12-10, macOS)

- `go test ./cmd/tw -run TestUpJoin`: refusals, bad join files, control-plane state, no OAuth read: pass.
- `make lint`: pass. `make test` (local; mbp unreachable): pass.
- `make e2e-placement`: pass, incl. new `TestUpJoinHermetic` (tw up on testcontrol, tw host add,
  tw up --join on a second state dir, host live in tw host ls, deploy --host h2, status/doctor/logs,
  tw down + plain tw up -> same host).
- `make e2e-tw-upgrade`: pass. `make e2e-upgrade`: pass. `make changes-check`: ok (cli-json).

## Gaps / follow-ups

- `tw uninstall` on a joined host still wants a healthy mgmt (use `--force`); not in #744.
- The joined host agent doesn't get `-self-upgrade` (fleet upgrades); `tw upgrade` on the host works.
- `tw upgrade` on a joined host isn't covered by an e2e (its health gate is unit-simple).
