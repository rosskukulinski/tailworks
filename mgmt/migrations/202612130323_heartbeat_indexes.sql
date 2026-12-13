-- Issue #898: the heartbeat path's lookups. Every heartbeat finds the host
-- by its tailnet node (TailnetHandler) and reads the host's deployments
-- (Assignments, AssignmentsVersion); without these every one of them
-- scanned the whole table.
CREATE INDEX IF NOT EXISTS hosts_node ON hosts (node_id);
CREATE INDEX IF NOT EXISTS deployments_host ON deployments (host_id, created_at);
