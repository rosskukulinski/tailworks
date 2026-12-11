Last update: 2026-12-10 17:20 PT. #542 phase 2, Gap 4: encryption of replicated DO storage documented; stale #501 limit corrected.

# DO replication: encryption docs (#542 Gap 4)

The issue's item: "Encryption (Gap 4): rely on the bucket's server-side
encryption, as R2 blobs do. Document it, and decide whether per-tenant
encryption is needed before going to the default-on stage."

## Change (docs only)

- `docs/do-replication.md`: new "Encryption" section. What's in the bucket
  (readable pages), per backend how encryption at rest is set (R2, S3
  SSE-S3 / SSE-KMS with the KMS permissions, Cloud Storage, self-hosted),
  that it must be the bucket's default (no SSE-C), one key for every
  tenant, in transit, and the host's local copy.
- Same file, Known limits: the #501 bullet said outbound calls from a host
  resuming from a stall aren't fenced. #501 was fixed by the stall fence
  (#556, then #572 and #769), which covers replicated workloads (they keep
  `fence=true`). Rewritten to say so, with the residual (a request that
  left before the stall) pointing at fencing tokens.
- ADR-056 Gap 4: settled for the opt-in version, links the section.

## Left open

Whether per-tenant encryption is needed before replication is on by
default: a decision for the maintainer, not made here.

## Tests

- `sh scripts/docs-only.sh`: docs-only. `make lint-docs test-docs`: pass.
