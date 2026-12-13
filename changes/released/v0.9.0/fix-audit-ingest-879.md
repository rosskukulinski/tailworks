---
kind: security
upgrade: [schema-expand, protocol, cli-json]
---
mgmt now annotates the host audit records it has reason to doubt instead
of taking them at face value (issue #879, from the December 2026 security
audit). A host may append records only about workloads it has been
assigned; one it was assigned earlier still may, and every host dates its
own records, so a host that had lost a workload could place signed,
chain-valid records anywhere in another host's timeline. Every such record
is still kept, chain and signature intact, with mgmt's note beside it:
`ingest.servedByStale` (and `assignedTo`, the host that holds the workload
now) when the host had lost the workload more than 60 s before the record
arrived, and `ingest.tsOriginal` with `tsClamp` when the record's time was
more than 60 s behind or 5 s ahead of mgmt's clock, or not a time, in which
case the record is indexed at the edge of that window. `GET /v1/audit` and
`tw audit --json` carry the note as `ingest`; `tw audit` and the console
show it as `⚠`. The note is mgmt's, outside the hashed body: chains verify
as before, and `raw` keeps the record as the host signed it.

Operator action: none. The migration adds a column to `audit` (empty by
default); records from before it carry no note.
