-- Issue #837: a host's active deployments, as its last heartbeat reported
-- them (`tw host ls` WORKLOADS). live_nodes stays the ready-object count.
ALTER TABLE hosts ADD COLUMN workloads BIGINT NOT NULL DEFAULT 0;
