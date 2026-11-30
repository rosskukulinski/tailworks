-- Issue #600: the latest cron minute a host reported for each workload
-- (mgmt/cronlast.go), handed to the host the workload moves to so it
-- doesn't rerun a minute the old host ran. Unix ms, UTC.
CREATE TABLE IF NOT EXISTS workload_cron_last (
  tenant_id TEXT NOT NULL, workload TEXT NOT NULL, minute BIGINT NOT NULL,
  PRIMARY KEY (tenant_id, workload));
