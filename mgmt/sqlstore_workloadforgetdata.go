package mgmt

import (
	"context"
	"database/sql"
	"strings"
)

// ---- workload forget: the workload's data (#840 follow-up) ----
//
// Forgetting a workload deletes its platform stores (KV, D1, R2 indexes:
// stores and store_entries, a rebuild in progress included) and the queues
// it alone declared (queues and queue_messages), in ForgetWorkload's
// transaction. Their data keys are custody entries, deleted by mgmt
// (workloadforgetdata.go) around the transaction.

// workloadDataIncs are a workload's store and queue incarnations: what
// names their data keys in custody.
type workloadDataIncs struct {
	Stores []string // stores' incarnations, and a rebuild's (rejournal_inc)
	Queues []string
}

// workloadDataStore is implemented by SQLStore.
type workloadDataStore interface {
	// WorkloadDataIncs lists the incarnations of the workload's stores and
	// of the named queues.
	WorkloadDataIncs(ctx context.Context, tenantID, workload string, queues []string) (workloadDataIncs, error)
}

func (s *SQLStore) WorkloadDataIncs(ctx context.Context, tenantID, workload string, queues []string) (workloadDataIncs, error) {
	return s.workloadDataIncs(ctx, s.db, tenantID, workload, queues)
}

func (s *SQLStore) workloadDataIncs(ctx context.Context, db columnQuerier, tenantID, workload string, queues []string) (workloadDataIncs, error) {
	var out workloadDataIncs
	var err error
	if out.Stores, err = s.column(ctx, db, `SELECT incarnation FROM stores WHERE tenant_id=? AND workload=?
		UNION SELECT rejournal_inc FROM stores WHERE tenant_id=? AND workload=? AND rejournal_inc<>'' ORDER BY 1`,
		tenantID, workload, tenantID, workload); err != nil {
		return out, err
	}
	if len(queues) == 0 {
		return out, nil
	}
	args := []any{tenantID}
	for _, q := range queues {
		args = append(args, q)
	}
	out.Queues, err = s.column(ctx, db, "SELECT incarnation FROM queues WHERE tenant_id=? AND name IN ("+forgetPlaceholders(len(queues))+") ORDER BY incarnation", args...)
	return out, err
}

// forgetPlaceholders is "?,?,…" (n of them).
func forgetPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// forgetWorkloadDataTx deletes, in ForgetWorkload's transaction, the
// workload's stores with their entries and the queues f.Queues with their
// messages. It counts them in out.Counts and returns their incarnations.
func (s *SQLStore) forgetWorkloadDataTx(ctx context.Context, tx *sql.Tx, f workloadForget, out *workloadForgotten) error {
	incs, err := s.workloadDataIncs(ctx, tx, f.TenantID, f.Workload, f.Queues)
	if err != nil {
		return err
	}
	out.Data = incs
	if out.Stores, err = s.column(ctx, tx, "SELECT kind || '/' || name FROM stores WHERE tenant_id=? AND workload=? ORDER BY kind, name", f.TenantID, f.Workload); err != nil {
		return err
	}
	type del struct {
		key  string
		q    string
		args []any
	}
	var dels []del
	for _, inc := range incs.Stores {
		dels = append(dels, del{"storeEntries", "DELETE FROM store_entries WHERE incarnation=?", []any{inc}})
	}
	dels = append(dels, del{"stores", "DELETE FROM stores WHERE tenant_id=? AND workload=?", []any{f.TenantID, f.Workload}})
	for _, inc := range incs.Queues {
		dels = append(dels, del{"queueMessages", "DELETE FROM queue_messages WHERE incarnation=?", []any{inc}})
	}
	if len(f.Queues) > 0 {
		args := []any{f.TenantID}
		for _, q := range f.Queues {
			args = append(args, q)
		}
		if out.Queues, err = s.column(ctx, tx, "SELECT name FROM queues WHERE tenant_id=? AND name IN ("+forgetPlaceholders(len(f.Queues))+") ORDER BY name", args...); err != nil {
			return err
		}
		dels = append(dels, del{"queues", "DELETE FROM queues WHERE tenant_id=? AND name IN (" + forgetPlaceholders(len(f.Queues)) + ")", args})
	}
	for _, d := range dels {
		res, err := tx.ExecContext(ctx, s.q(d.q), d.args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			out.Counts[d.key] += n
		}
	}
	return nil
}
