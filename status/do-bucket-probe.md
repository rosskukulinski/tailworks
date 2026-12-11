Last update: 2026-12-09 PT. Google Cloud Storage (gs://) through hostd's proxy; the startup check now runs in the single-process host too.

## Google Cloud Storage, and the single-process host (2026-12-09, second change)

- `--do-bucket gs://bucket/prefix`, with HMAC keys. The endpoint defaults to `https://storage.googleapis.com`, the region to `auto`.
  - workerd still speaks S3 to hostd's loopback proxy. `hostd/dobucket/gcs.go` translates both ways, as workerd's own GCS dialect (`server/cluster/gcs.rs`) does:
    - `If-None-Match: *` becomes `x-goog-if-generation-match: 0`, and `If-Match` becomes `x-goog-if-generation-match: <gen>`. An `If-Match` that isn't a generation gets 412 without reaching the bucket.
    - `x-goog-generation` is answered as the ETag.
    - `x-amz-meta-*` and `x-goog-meta-*` are swapped in each direction.
    - Reads send `Accept-Encoding: gzip`.
  - The bucket check uses the same translation.
  - `hostd/r2` SigV4 now signs `x-goog-*` headers.
  - Listings pass through unchanged, because workerd's parser already prefers `<Generation>`.
- The startup check moved from `cmd/tw-hostd` into `hostdrun.New` (`internal/hostdrun/dobucket.go`), so the host inside a single-process `tw up` runs it too.
- Tests:
  - `go test -race ./hostd/dobucket/`: pass (`TestCheckGCS`, `TestProxyGCS`, `TestGCSHeaderTranslation`).
  - `go test ./internal/hostdrun/ -run TestNewRefusesUnsupportedDOBucket`: pass.
  - `go test ./cmd/tw/ -run 'TestUpDOBucket|TestDoctorDOBucket'`: pass.
  - `TestHostdGCS` (e2e, real workerd and hostd against an in-memory fake of the XML API that ignores S3 conditions): pass. Over startup, writes and a redeploy, the fake saw 33 generation-0 creates and 38 generation replaces, with 48 refused and no S3 conditional headers.
  - `make lint`: pass.
  - `make test`: pass.
  - `make e2e-do-cluster`: pass (16 tests, 309 s, now including `TestHostdGCS`).
- Not tested against Cloud Storage itself (no credentials or gcloud here). In particular, unverified:
  - that `x-goog-if-generation-match` is honoured on HMAC/SigV4 requests;
  - that region `auto` signs;
  - that ListObjectsV2 returns `<Generation>`.

  Run `tw doctor` against a real bucket before calling it supported.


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
