---
kind: feature
upgrade: []
---
Replicated Durable Object storage (`--do-bucket`) runs on a patched workerd,
which releases now ship as `bin/workerd-cluster`, next to `bin/workerd`
(ADR-patched-workerd). It is the pinned workerd with two opt-in cluster-mode
changes, built by the fork
https://github.com/rosskukulinski/tailworks-workerd, and only replicated
workloads run it:

- A bucket outage stops only a workload's Durable Objects. Its stateless
  Worker keeps serving; `tw status` shows `bucket_unreachable`, and hostd
  restarts workerd once the bucket answers (#696).
- After a workerd crash, its objects answer at once instead of about 20
  seconds later: each instance keeps its cluster node id across restarts
  (#697).

On a host without the patched binary, such as a build from source with the
npm workerd, replicated workloads behave as before. Python Workers keep the
stock workerd.
