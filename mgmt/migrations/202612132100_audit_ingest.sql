-- Issue #879 (audit-2026-12 security-mgmt SM-04): what mgmt noted about a
-- host record as it stored it (audit_ingest_checks.go): the host was no
-- longer assigned the object's workload, or the record's ts was placed at
-- the edge of mgmt's window instead of where the host put it. mgmt's own
-- note, like seq and chain: outside the hashed body, so the chain verifies
-- with or without it, and raw keeps the record as the host signed it. JSON
-- (AuditIngest); '' for every record before this migration and for most
-- after. A column, not a side table: it is written with the row and never
-- backfilled, and audit rows are append-only.
ALTER TABLE audit ADD COLUMN ingest TEXT NOT NULL DEFAULT '';
