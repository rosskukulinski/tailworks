# readme-quickstart-483

Issue #483: README quick start in three steps, and every next-step hint
agrees.

## Done

- README quick start: (1) install, ending with `tw doctor`; (2) `tw up`, with
  the one `tag:tw` line and a three-row scope table (Services › Write moved
  to INSTALL.md#the-oauth-client); (3) `tw init hello && cd hello && tw
  deploy`, then curl and logs. The caller-grant mechanics and the
  paste-it-yourself path moved under Next; the Headscale link stays in the
  intro.
- The whole operator snippet moved from README into INSTALL.md (the OAuth
  client, step 1). `TestDocPolicySnippetsMatchCode` counts updated
  (README 0 + the tag:tw line, INSTALL 1).
- Hints: install.sh → `Next: tw doctor   then   tw up`; `tw up` (ready
  line), `tw link`, main.go's package doc and INSTALL.md's developer-machine
  block → `tw init hello && cd hello && tw deploy`; `tw init` and
  create-tailworks → `cd <dir> && tw deploy` then `tw dev` (node-workflow's
  `npm install` and ai-agent's mcp line kept); `not_up`'s fix → `tw up   (on
  the host)` as up.go already said.
- docs/troubleshooting.md and INSTALL.md's first-deploy text use the
  `hello` app instead of `support`; object class tags are
  `tag:tw-hello-<class>`.

## Not done

- The `tenant-host-install-microvm-hint` fold-in: it applies only if
  install.sh's Linux summary line is touched, and it isn't here (only the
  final `Next:` line changed).

## Tests

- `make lint`: ok (after merging origin/master).
- `make test` (offloaded to mbp with mbp-test.sh): ok, no failures.
- `make install-test`: ok (install.sh's Next line changed).
- `make templates-typecheck test-sdk`: ok (create-tailworks hint changed).
- `make cli-docs`: no change to docs/cli.md.
- `make demo-test`: not run; no demo-relevant output changed (the demo
  scripts don't read the init, up or link hints).
