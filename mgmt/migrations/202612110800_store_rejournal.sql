-- ADR-060 I.13: a store whose journal was rebuilt from its live copy
-- (`tw store rejournal`) is pinned to journaling: journal_pinned_at is when
-- (0 = not pinned), and mgmt refuses its retire until `--release`.
-- rejournal_inc and rejournal_head are a rebuild in progress: the new
-- incarnation its entries are written under, and the last seq written.
ALTER TABLE stores ADD COLUMN journal_pinned_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE stores ADD COLUMN rejournal_inc TEXT NOT NULL DEFAULT '';
ALTER TABLE stores ADD COLUMN rejournal_head BIGINT NOT NULL DEFAULT 0;
