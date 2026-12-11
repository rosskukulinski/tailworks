package mgmt

import (
	"context"
	"database/sql"
	"errors"

	"github.com/rosskukulinski/tailworks/internal/version"
)

// Retired store journals (ADR-060 I.11), SQL side: three columns of the
// store's row (migration 202612110300_store_retire).
const storeRetiredCols = "retired_seq, retired_at, retired_host, journal_purged_at"

// errStoreRetired: the store's journal was handed over to replicated DO
// storage; it takes no appends.
var errStoreRetired = errors.New("store_replicated")

// storeRetireJournal is implemented by stores that can retire a platform
// store's journal (SQLStore).
type storeRetireJournal interface {
	// RetireStore marks the store of incarnation inc retired at its head,
	// if its head is after (errStoreConflict otherwise; ErrNotFound: no
	// such store). Retiring a store already retired at that incarnation
	// and head is a no-op that returns it (retired false: this call didn't
	// retire it). In the same transaction it
	// raises the schema's minimum tw-mgmt version to minBinary ("" or a
	// dev build: leave it), so an older tw-mgmt can't open the database
	// and serve the frozen journal (ADR-060 REC.17).
	RetireStore(ctx context.Context, tenantID, workload, kind, name, inc string, after int64, host string, now int64, minBinary string) (st StoreInfo, retired bool, err error)
}

func (s *SQLStore) RetireStore(ctx context.Context, tenantID, workload, kind, name, inc string, after int64, host string, now int64, minBinary string) (StoreInfo, bool, error) {
	var st StoreInfo
	retired := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		st, err = scanStore(tx.QueryRowContext(ctx, s.q("SELECT "+storeCols+" FROM stores WHERE tenant_id=? AND workload=? AND kind=? AND name=?"+s.forUpdate()),
			tenantID, workload, kind, name))
		if err != nil {
			return err
		}
		if st.Incarnation != inc || st.Head != after {
			return errStoreConflict
		}
		if st.Retired != nil {
			return nil // already retired at this head: the caller's retry
		}
		if st.JournalPinnedAt != 0 {
			return errStorePinned // storerejournal.go
		}
		retired = true
		st.Retired = &StoreRetired{Seq: st.Head, At: now, Host: host}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE stores SET retired_seq=?, retired_at=?, retired_host=? WHERE tenant_id=? AND workload=? AND kind=? AND name=?"),
			st.Retired.Seq, now, host, tenantID, workload, kind, name); err != nil {
			return err
		}
		return raiseMinBinary(ctx, tx, s, minBinary)
	})
	return st, retired && err == nil, err
}

// raiseMinBinary sets the schema's minimum tw-mgmt version to v if v is a
// release newer than the current minimum (never lowers it).
func raiseMinBinary(ctx context.Context, tx *sql.Tx, s *SQLStore, v string) error {
	if v == "" || version.IsDev(v) {
		return nil
	}
	nv, err := version.Parse(v)
	if err != nil {
		return nil
	}
	var cur string
	err = tx.QueryRowContext(ctx, s.q("SELECT v FROM schema_meta WHERE k=?"), metaMinBinary).Scan(&cur)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if cv, perr := version.Parse(cur); cur != "" && perr == nil && nv.Compare(cv) <= 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, s.q("INSERT INTO schema_meta (k, v) VALUES (?, ?) ON CONFLICT (k) DO UPDATE SET v=excluded.v"), metaMinBinary, nv.String())
	return err
}

// retiredJournalPurger is implemented by stores that can delete retired
// journals (SQLStore; storerecover.go).
type retiredJournalPurger interface {
	// PurgeRetiredJournals deletes the entries of every store retired
	// before `before` whose retired journal is still kept, marks it purged
	// at now, and returns those stores.
	PurgeRetiredJournals(ctx context.Context, before, now int64) ([]StoreInfo, error)
}

func (s *SQLStore) PurgeRetiredJournals(ctx context.Context, before, now int64) ([]StoreInfo, error) {
	var out []StoreInfo
	err := s.tx(ctx, func(tx *sql.Tx) error {
		out = nil
		rows, err := tx.QueryContext(ctx, s.q("SELECT "+storeCols+" FROM stores WHERE retired_at > 0 AND retired_at < ? AND journal_purged_at = 0 ORDER BY tenant_id, workload, kind, name"+s.forUpdate()), before)
		if err != nil {
			return err
		}
		for rows.Next() {
			st, err := scanStore(rows)
			if err != nil {
				rows.Close()
				return err
			}
			out = append(out, st)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i, st := range out {
			if _, err := tx.ExecContext(ctx, s.q("DELETE FROM store_entries WHERE incarnation=?"), st.Incarnation); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.q("UPDATE stores SET entries=0, bytes=0, journal_purged_at=? WHERE tenant_id=? AND workload=? AND kind=? AND name=?"),
				now, st.TenantID, st.Workload, st.Kind, st.Name); err != nil {
				return err
			}
			out[i].Entries, out[i].Bytes, out[i].Retired.JournalPurgedAt = 0, 0, now
		}
		return nil
	})
	return out, err
}
