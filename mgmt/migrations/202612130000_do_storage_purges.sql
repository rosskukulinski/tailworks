-- Issue #834: `tw undeploy --purge-storage` deletes a stopped workload's
-- Durable Object storage and keeps everything else. do_storage_purges: a
-- workload whose DO storage (tenants/<tenant>/workloads/<workload>/do,
-- do.img, do.epoch; its DO replication data in the bucket) a host that ran
-- it has not deleted yet; listed in the host's heartbeat reply
-- (purgeDOStorage) until the host reports it done (purgedDOStorage).
-- created_at is when it was asked for: a deployment of the workload made
-- after it supersedes it (the storage is the new deployment's).
CREATE TABLE IF NOT EXISTS do_storage_purges (
  host_id TEXT NOT NULL, tenant_id TEXT NOT NULL, workload TEXT NOT NULL, created_at BIGINT NOT NULL,
  PRIMARY KEY (host_id, tenant_id, workload));
