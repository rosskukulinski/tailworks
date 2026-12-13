-- Issue #899: the reaper reads live objects by status every tick. objects'
-- indexes all lead with another column (parent_id, root_id, created_at,
-- tenant_id), so `status IN (<live>)` scanned every dead object too, and
-- dead objects accumulate until a purge. (status, created_at, id) serves
-- the reaper's candidate queries (sqlstore_reaper.go) and any list by
-- status in creation order.
CREATE INDEX IF NOT EXISTS objects_status_created ON objects (status, created_at, id);
