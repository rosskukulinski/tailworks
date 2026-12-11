-- ADR-056 (#680 follow-up): a host with a DO bucket (tw-hostd -do-bucket)
-- reports each workload's DO storage replication in its heartbeat
-- (DeploymentReport.doReplication): replicated, local (and why), or
-- bucket_unreachable. One row per deployment, written only when it
-- changes (mgmt/doreplication.go); GET /v1/deployments/{id} shows it.
CREATE TABLE IF NOT EXISTS deployment_do_replication (
  deployment_id TEXT PRIMARY KEY, host_id TEXT NOT NULL, state TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '', updated_at BIGINT NOT NULL);
