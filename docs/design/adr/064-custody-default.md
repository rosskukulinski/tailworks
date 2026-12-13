# ADR-064: mgmt's custody is an AES-256-GCM file store by default, setec as an option; node state stays on the host and there are no per-object DEKs

**Date:** 2026-12-12
**Status:** Accepted (2026-12-12), recording what has shipped since tailworks
0.1 and superseding [ADR-018](018-use-setec-node-key-dek-custody.md). Built:
`mgmt/custody.go` (`Custody`, `FileCustody`, `SetecCustody`,
`CustodyFingerprint`), `tw-mgmt -custody file|setec` (`cmd/tw-mgmt/main.go`,
`internal/mgmtd`), `tw custody migrate` (`mgmt/custodymigrate.go`, #295),
`tw backup` (which copies the custody key). Results: `mgmt:TestFileCustody`,
`mgmt:TestSetecCustody`, [INSTALL.md](../../INSTALL.md#what-is-durable-where),
the RFC As built row "§4.4, §4.8". Backfilled from the 2026-12 ADR review
(issue #918).

## Context

- ADR-018 proposed setec for node keys and per-object DEKs, namespaced per
  tenant and object, released by the controller to the lease holder. setec
  is a separate service with its own node, grants and bootstrap, which
  `tw up` (ADR-021) cannot assume on a laptop or a homelab.
- What mgmt has to keep secret: auth keys in flight (minted, not yet used),
  tenant OAuth client secrets (ADR-042), worker secrets (ADR-034), the
  sealing keys of platform-store journals (ADR-044) and the microVM volume
  keys (ADR-024). Node keys are different: a tsnet node's state is created
  on the host that runs it and has to be there.
- A host is trusted for the leases it holds (`security/THREAT-MODEL.md`
  B4), so a key the host needs can be released to it at its lease epoch;
  what custody protects is the copy at rest in mgmt, and the keys of
  workloads a host does not hold.

## Decision

1. **Custody is an interface** (`mgmt.Custody`: `Put`, `Get`, `Delete` by
   name; names like `tw/<tenant>/<object>/authkey`) with two backends:
   **`file`**, the default, and **`setec`** (`tw-mgmt -custody setec
   -setec-url …`).
2. **The file store** keeps one AES-256-GCM sealed file per secret under
   `<state>/mgmt/custody` (dir 0700), with the key in `custody.key` (0600).
   The secret's name is bound as additional data, so a file cannot be
   swapped for another name. Files are stored under a hash of the name;
   `custody_names` in mgmt's database indexes them so a tenant can be
   purged and a migration can enumerate them.
3. **Replicas need a shared custody.** A file custody is never shared
   (`CustodyFingerprint` is `file:<host>:<dir>`; replicas on one store that
   disagree are refused, F6), so several `tw-mgmt` replicas on Postgres use
   setec. `tw custody migrate` moves a file custody to setec and refuses if
   any entry cannot be mapped back to a name (#295).
4. **Node state stays on the host** (`<state>/tenants/<id>/nodes`), never
   in custody. **There is no per-object DEK.** Durable Object storage on the
   process tier is plain on the host's disk; on the microVM tier a
   per-workload volume key (ADR-024) is released to the lease holder; with
   a DO bucket, replicated storage relies on the bucket's encryption at rest
   (ADR-056 Gap 4, ADR-060 Q.17).
5. **`tw backup` copies the custody directory** with `mgmt.db`; the backup
   holds the custody key and mgmt's node key, so it is stored like a secret.

## Alternatives considered

- **setec as the only custody (ADR-018 decision 1).** A second service, its
  own node and grants, and a bootstrap step before `tw up` could mint
  anything: too heavy for the first run ADR-021 optimises for. Kept as the
  backend for replicas, where a shared store is needed anyway.
- **A KMS-wrapped store (ADR-009/SEC-8, ADR-013's "issuer key in KMS").**
  Nothing self-hosted to wrap with; the WIF issuer the KMS key was for was
  removed by ADR-042.
- **Per-object DEKs with node keys in custody (ADR-018 decision 1).** Would
  let mgmt crypto-shred one object and keep node keys off the host's disk;
  costs a key release per object start on the path ADR-031 measures in the
  hundreds of milliseconds, and one custody entry per object. Not built;
  the microVM volume key is the per-workload version of it.
- **Plaintext secrets in mgmt's database.** A database dump or a replica's
  backup would then hold every tenant's credentials; rejected.

## Consequences and residual risks

- `tw up` needs no secrets service; the custody key and the database
  together are the install's secret, which `tw backup` says plainly.
- mgmt's process holds the custody key and can open any entry: the mgmt
  operator holds every credential (ADR-034's trust statement). On `tw up`
  that process also supervises tenant code (ADR-021 as amended, ADR-063).
- A file custody cannot be shared, so scaling to replicas means migrating
  to setec first; the fingerprint check (F6) refuses replicas that
  disagree.
- No per-object DEK means no crypto-shred of a single object and no
  at-rest encryption of process-tier DO storage by tailworks; the
  operator's disk encryption or the microVM tier provides it.
- Residual: the design that would take tenant plaintext out of mgmt's
  process for stores (host-side sealing with a key released at the lease,
  ADR-060 X.3) is recorded, not built; ADR-060 removed mgmt from the path
  where a bucket exists instead.
