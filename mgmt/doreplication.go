package mgmt

import (
	"context"
	"database/sql"
	"errors"
)

// Replicated DO storage (ADR-056, docs/do-replication.md): a host with a
// bucket (tw-hostd -do-bucket) reports each workload's replication in its
// heartbeat (DeploymentReport.doReplication). mgmt keeps the latest per
// deployment, so `tw status` and GET /v1/deployments/{id} show a workload
// whose bucket is unreachable, from any replica.

// DOReplication is a workload's DO storage replication: State is
// replicated, local (Detail: why) or bucket_unreachable.
type DOReplication struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// DO replication states.
const (
	DOReplicated        = "replicated"
	DOLocal             = "local"
	DOBucketUnreachable = "bucket_unreachable"
)

// doReplicationStore is implemented by SQLStore.
type doReplicationStore interface {
	// SetDOReplication records a deployment's replication as hostID
	// reports it, if the deployment is on hostID. It writes nothing when
	// the stored value is the same.
	SetDOReplication(ctx context.Context, hostID, deploymentID string, r DOReplication, now int64) error
	// DOReplication is a deployment's last report (nil: none).
	DOReplication(ctx context.Context, deploymentID string) (*DOReplication, error)
}

// recordDOReplication stores a heartbeat's reported replication.
func (m *Mgmt) recordDOReplication(ctx context.Context, hostID string, d DeploymentStatus) {
	s, ok := m.store.(doReplicationStore)
	if !ok || d.DOReplication == nil || d.DeploymentID == "" {
		return
	}
	r := *d.DOReplication
	switch r.State {
	case DOReplicated, DOLocal, DOBucketUnreachable:
	default:
		return
	}
	if len(r.Detail) > 2048 {
		r.Detail = r.Detail[:2048]
	}
	if err := s.SetDOReplication(ctx, hostID, d.DeploymentID, r, m.now().UnixMilli()); err != nil {
		m.log.Warn("DO replication status not stored", "host", hostID, "deployment", d.DeploymentID, "err", err)
	}
}

// doReplicationFor is the deployment's last reported replication (nil:
// none).
func (m *Mgmt) doReplicationFor(ctx context.Context, deploymentID string) *DOReplication {
	s, ok := m.store.(doReplicationStore)
	if !ok {
		return nil
	}
	r, err := s.DOReplication(ctx, deploymentID)
	if err != nil {
		return nil
	}
	return r
}

func (s *SQLStore) SetDOReplication(ctx context.Context, hostID, deploymentID string, r DOReplication, now int64) error {
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO deployment_do_replication (deployment_id, host_id, state, detail, updated_at)
		SELECT id, host_id, ?, ?, ? FROM deployments WHERE id=? AND host_id=?
		ON CONFLICT (deployment_id) DO UPDATE SET host_id=excluded.host_id, state=excluded.state, detail=excluded.detail, updated_at=excluded.updated_at
		WHERE deployment_do_replication.state <> excluded.state OR deployment_do_replication.detail <> excluded.detail OR deployment_do_replication.host_id <> excluded.host_id`),
		r.State, r.Detail, now, deploymentID, hostID)
	return err
}

func (s *SQLStore) DOReplication(ctx context.Context, deploymentID string) (*DOReplication, error) {
	var r DOReplication
	err := s.db.QueryRowContext(ctx, s.q("SELECT state, detail FROM deployment_do_replication WHERE deployment_id=?"), deploymentID).Scan(&r.State, &r.Detail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}
