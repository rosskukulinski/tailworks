---
kind: feature
upgrade: []
---
Replicated Durable Object storage now checks your bucket before relying on
it. `tw up --do-bucket` checks a new or changed bucket and refuses one that
can't keep two hosts from owning the same object. That includes a bucket
that ignores `If-None-Match` or `If-Match`, lets racing conditional writes
both succeed, or answers with weak ETags. The new error codes are
`do_bucket_unsupported`, `do_bucket_denied` and `do_bucket_unreachable`.
`tw doctor` runs the same check (`do_bucket`), and `tw-hostd -do-bucket`
runs it at startup. workerd's own check sends one write at a time, so it
misses races. docs/do-replication.md now has a "Which buckets work" section,
with setup steps for R2 and AWS S3. Garage and Google Cloud Storage's S3 API
don't work.

Operator action: a `tw-hostd -do-bucket` whose bucket fails the check, or
refuses its credentials, no longer starts. Run `tw doctor` before you
upgrade.
