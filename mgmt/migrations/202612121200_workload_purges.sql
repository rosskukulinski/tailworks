-- Issue #840: `tw undeploy --forget` deletes a workload's deployment history
-- and its Durable Object storage. workload_purges: a forgotten workload
-- whose local state (tenants/<tenant>/workloads/<workload>/, its DO
-- replication data in the bucket) a host that ran it has not removed yet;
-- listed in the host's heartbeat reply (purgeWorkloads) until the host
-- reports it done (purgedWorkloads).
CREATE TABLE IF NOT EXISTS workload_purges (
  host_id TEXT NOT NULL, tenant_id TEXT NOT NULL, workload TEXT NOT NULL, created_at BIGINT NOT NULL,
  PRIMARY KEY (host_id, tenant_id, workload));
