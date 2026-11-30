# fix-r2-move-grace

`e2e/placement` `TestR2MoveBetweenHosts` broke on master after #687: R2's
garbage collector now keeps a superseded blob for a 10-minute grace (#666),
and the test expects a deleted multipart object's blobs to leave S3 within
10 s. The test's hosts now run with `-r2-gc-grace 1s`. No production change.

Tests: `make e2e-placement` (all 3 pass), `make lint`.
