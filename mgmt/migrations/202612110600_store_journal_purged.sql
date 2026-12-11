-- ADR-060 REC.16a: when mgmt deleted a retired store journal's entries
-- (7 days after the hand-over while cluster mode is experimental). 0 = the
-- retired journal is still kept, and `tw store recover` can use it.
ALTER TABLE stores ADD COLUMN journal_purged_at BIGINT NOT NULL DEFAULT 0;
