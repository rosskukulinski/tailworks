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
misses races. The host inside a single-process `tw up` runs it at startup too.
docs/do-replication.md now has a "Which buckets work" section, with setup
steps for R2, AWS S3 and Google Cloud Storage. Garage doesn't work.

Google Cloud Storage works as `--do-bucket gs://bucket/prefix`, with an
HMAC key in `--do-bucket-credentials`. Cloud Storage ignores `If-Match` and
`If-None-Match` on a PUT, so tw-hostd's bucket proxy turns them into
generation preconditions and reports generations as versions, as workerd's
own Cloud Storage client does. Given as `s3://`, Cloud Storage fails the
check.

Operator action: a host with a DO bucket (`tw-hostd -do-bucket`, or
`tw up --do-bucket`) whose bucket fails the check, or refuses its
credentials, no longer starts. Run `tw doctor` before you
upgrade.
