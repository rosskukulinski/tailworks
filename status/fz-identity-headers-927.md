Last update: 2026-12-12 PT. #927 (FZ-07): the identity-header strip folds `_` to `-` for every header name, not only the x-tw-/tw- family.

## What changed

- `netd/ingress.go` `isIdentityHeader`: lowercases the name and replaces
  `_` with `-` once before matching, so `Tailscale_User_Login`,
  `X_Forwarded_For`, `CF_Connecting_IP`, `X_Real_IP`, `True_Client_IP`,
  `Tailnet_Assertion`, `Proxy_Authorization` (and `X_TW_CF`) are stripped.
  The separate `x_tw_` / `tw_` prefix entries are gone.
- `netd/fuzz_identityheaders_test.go`: asserts the underscore spelling for
  every name in `setByTailworks`; the `switch` and the strict-mode gate are
  removed.
- `netd/identity_headers_test.go`: underscore spellings of each family pinned
  as spoofed; `twilio_signature`, `x_request_id` pinned as kept.
- `security/LEDGER.md`: H-identity-underscore marked fixed (#927).

## Commands run

- `TW_FUZZ_STRICT=1 go test -run 'IdentityHeaders' ./netd/`: ok
- `go test ./security/attacks/`: ok
- `go test -run '^$' -fuzz=FuzzStripIdentityHeaders -fuzztime=30s ./netd/`: ok
- `make changes-check`: ok (no upgrade-relevant paths changed)
- `make lint test` (after merging origin/master): lint ok; tests ok for
  `netd/...` and `security/attacks`; `cmd/tw`, `mgmt` and `hostd` hit the
  20m package timeout locally because several other agents' test runs were
  loading the machine at the same time (several `mgmt.test` / `hostd.test`
  processes from other worktrees). Those packages don't exercise this
  change; CI runs them.
- Skipped: `make e2e-public` (needs credentials and a real tailnet).
