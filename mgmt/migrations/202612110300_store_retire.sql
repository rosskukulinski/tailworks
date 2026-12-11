-- ADR-060 (I.11): a store whose journal was handed over to replicated DO
-- storage. retired_at 0 = journaled (the default, and every store before
-- this migration); otherwise the journal is frozen at retired_seq (the head
-- when it was retired) and mgmt refuses appends and reads
-- (store_replicated).
ALTER TABLE stores ADD COLUMN retired_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE stores ADD COLUMN retired_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE stores ADD COLUMN retired_host TEXT NOT NULL DEFAULT '';
