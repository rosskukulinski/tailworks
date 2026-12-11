# docs-hello-node-name

Since #735 a workload's node is `tw-<workload>`, so the hello app's
address is `tw-hello.<tailnet>.ts.net`, not `tw-hello-<id>`. Fixed the four
places that still showed the old name (README step 3, INSTALL.md,
troubleshooting.md). Spotted while landing #741, whose run of `tw deploy`
printed `tw-to-do-list-kv-template.<tailnet>.ts.net`.

Tests: `make lint-docs test-docs` passes; `sh scripts/docs-only.sh` exits 0.
