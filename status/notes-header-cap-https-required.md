# notes-header-cap-https-required

Release-note fragments for two fixes that merged without one, because
`make changes-check` didn't ask (neither touches an upgrade-relevant path),
but both change behaviour that users see:

- `changes/fix-response-header-cap-1115.md` (#1115, PR #1120): an app
  answer with response headers over 1 MiB gets `503 upstream_unavailable`.
- `changes/fix-public-https-required-1119.md` (#1119, PR #1121): a public
  deploy on a tailnet without HTTPS certificates fails with
  `https_required`.

## Tests

See the PR.
