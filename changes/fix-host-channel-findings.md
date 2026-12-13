---
kind: security
upgrade: []
---
Three fixes from the December 2026 audit's fuzzing of the host's channels
(issues #1013, #1021, #1036).

- **tw-vmhelper closes the descriptors of every packet it refuses.** A
  process with tw-hostd's uid could send the root helper an empty packet
  carrying file descriptors (`sendmsg(2)` allows it; Go's writers never
  send one). The helper read it as the peer hanging up and left the
  descriptors open, up to 16 per packet, for the life of the process.
  Both sides of the helper socket now parse and close a refused packet's
  descriptors first, and an empty packet with descriptors is refused as
  malformed instead of read as EOF (#1021). The SCM_RIGHTS parser also
  skips a control message whose length is not whole descriptors instead
  of panicking; the kernel never writes one, so this was not reachable
  from the socket (#1013).
- **A tenant's timestamps are bounded.** A tail event whose `time` (or a
  log line's or exception's `t`) was past the year 9999 made a request
  record that `encoding/json` refuses to write, and tw-hostd dropped it
  silently while counting the invocation in its metrics. Every timestamp
  the platform worker reports is now taken only within a day of the
  host's clock; otherwise the host's time (or the record's, for a log
  line or exception) stands in, so the record is always written. Should
  a record ever fail to encode anyway, it is counted in `tw.logs.dropped`
  and said once in the host's log (#1036).

Operator action: none.
