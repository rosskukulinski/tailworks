Last update: 2026-12-11 01:00 PT. ADR-060 step 6 / #542 phase 5: what is durable where, per install shape.

- `docs/INSTALL.md` "What is durable where": a table of tenant DOs, KV/D1/R2
  indexes, R2 bytes, and mgmt's own data, without and with a DO bucket, and
  what to back up.
- `docs/design/RFC.md` As built: the `stord` and async-backup rows now say
  what replaced them (ADR-056, ADR-060).
- ADR-012 amended (2026-12-11); ADR-060 records what's built and that step
  3a was held for a fencing decision, then dropped (ADR-060 Q.19, revised 2026-12-11).

Tests: `make test-docs`, `make lint`.
