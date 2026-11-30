-- Issue #565: a move back to a host starts the workload's Durable Objects
-- empty. last_holder is the host that held the lease last (kept when the
-- lease is released, unlike holder); since_epoch is the epoch at which
-- the lease came to that host from another one (0 = not known: a lease
-- from before this migration). Assignments send since_epoch to the host
-- as leaseSince; local DO storage written before it is stale.
ALTER TABLE leases ADD COLUMN last_holder TEXT NOT NULL DEFAULT '';
ALTER TABLE leases ADD COLUMN since_epoch BIGINT NOT NULL DEFAULT 0;
UPDATE leases SET last_holder = holder;
