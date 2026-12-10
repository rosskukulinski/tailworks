Last update: 2026-12-09 PT. A bucket check for replicated DO storage: racing conditional writes, run by tw up, tw doctor and tw-hostd (#542).

## What's built

- `hostd/dobucket/check.go`: `Config.Check` runs against the operator's bucket, under
  `<prefix>_tw-bucket-check/<random>/`, and deletes what it wrote. It checks:
  - `If-None-Match: *` creates once, `If-Match` replaces only that version, and ETags are strong;
  - in 3 rounds each of 8 racing creates and 8 racing `If-Match` replaces, at most one succeeds, and the object holds the winner's body;
  - `ListObjectsV2`, `GET` and `DELETE` work.

  Failures are `unsupported`, `denied` (401/403, `NoSuchBucket`) or `unreachable` (transport, 5xx, 429).
  workerd's own startup check (`cluster.rs` `check_conditional_writes`) sends one write at a time, so it can't see a server
  where two racing conditional writes both win.
- `tw up --do-bucket` checks a new or changed bucket before saving it, and doesn't check the same bucket again on a later `tw up`.
  New codes: `do_bucket_unsupported`, `do_bucket_denied`, `do_bucket_unreachable` (`docs/errors.md`).
- `tw doctor`: a `do_bucket` check in the Storage group. It skips when no bucket is set, and warns rather than fails when the bucket is unreachable.
- `tw-hostd -do-bucket` (`cmd/tw-hostd/dobucket_check.go`): runs the check at startup. It refuses to start on `unsupported` or `denied`, and starts with a warning on `unreachable`.
- Docs: a "Which buckets work" section in `docs/do-replication.md`, covering:
  - how the check works;
  - a status table: R2, S3 and RustFS work; Garage and the GCS S3 interop API don't; MinIO, SeaweedFS and Ceph need the check;
  - setup steps for R2 and AWS S3 (an IAM policy scoped to the prefix, and the credentials-file refresh);
  - self-hosted guidance.

  `docs/r2.md` now notes that Garage works for R2 blobs but not for `--do-bucket`.
  Following the bring-your-own-bucket decision, tailworks still ships no storage.

## Tests

- `go test -race -count=1 ./hostd/dobucket/`: pass. A fake S3 covers a conforming bucket, one that ignores conditions, a racy check-then-write, weak ETags, 403, 503 and a closed port.
- `go test ./cmd/tw/ -run 'TestUpDOBucketFlags|TestDoctorDOBucket|TestDoctorChecksHaveGroups'`: pass.
- `make e2e-do-cluster`: pass (15 tests, 337 s, local RustFS container). The new `TestBucketCheck` runs the production check against RustFS.
- `TestBucketCheck` against the nas-1 RustFS (`TW_DOC_S3_ENDPOINT`): pass (0.43 s).
- `make lint`: pass. `make test`: pass.

## Gaps and next steps

- Not run against real R2 or AWS S3 (no credentials in this session).
- `gs://` (workerd's native GCS client) isn't supported. The hostd proxy speaks S3 only.
- The embedded hostd in single-process `tw up` doesn't run the check at startup. `tw up` checks when the bucket changes, and `tw doctor` checks any time.
