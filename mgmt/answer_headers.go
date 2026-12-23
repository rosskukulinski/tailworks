package mgmt

// answerHeaderMax bounds the headers mgmt reads of an answer from a server
// it doesn't trust with its memory: a webhook's URL, which the tenant
// chose, and a host (approvals, D1, logs, placement, pushes), which a
// hostile host (B4) controls. net/http reads up to 10 MiB of them by
// default, per request in flight, in the mgmt that serves every tenant.
// The answers mgmt reads are small (it reads at most 64 KiB of a
// webhook's body), so 64 KiB is ample, as for hostd's clients of the
// runtime (hostd's runtimeHeaderMax, #1112). Over it, the request fails
// with net/http's error, which names the cap (#1122).
const answerHeaderMax = 64 << 10
