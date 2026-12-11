package mgmt

import (
	"context"
	"database/sql"
	"errors"
)

// Rebuilding a retired store's journal from its live copy (ADR-060 I.13),
// SQL side: three columns of the store's row (migration
// 202612110800_store_rejournal).
const storeRejournalCols = "journal_pinned_at, rejournal_inc, rejournal_head"

// errStorePinned: the store's journal was rebuilt and pinned; it doesn't
// hand over again until released.
var errStorePinned = errors.New("store_pinned")

// errStoreNotRetired: a rebuild of a store whose journal is live.
var errStoreNotRetired = errors.New("store_not_retired")

// storeRejournalJournal is implemented by stores that can rebuild a
// retired journal (SQLStore).
type storeRejournalJournal interface {
	// RejournalBegin starts a rebuild of a retired store's journal under
	// incarnation inc (errStoreNotRetired if it is journaled). It drops a
	// rebuild left unfinished and returns its incarnation ("" = none).
	RejournalBegin(ctx context.Context, tenantID, workload, kind, name, inc string) (stale string, err error)
	// RejournalAppend adds entries to the rebuild of incarnation inc
	// (errStoreConflict for another) and returns its last seq.
	RejournalAppend(ctx context.Context, tenantID, workload, kind, name, inc string, entries []storeEntryIn,
		seal func(seq int64, data []byte) ([]byte, error)) (int64, error)
	// RejournalCommit makes the rebuild of incarnation inc the store's
	// journal: the old one's entries go, the store is journaled again and
	// pinned at now. errStoreFull past maxBytes. Returns the old
	// incarnation and the store.
	RejournalCommit(ctx context.Context, tenantID, workload, kind, name, inc string, maxBytes, now int64) (string, StoreInfo, error)
	// SetJournalPinned sets (at > 0) or clears (0) the store's pin.
	SetJournalPinned(ctx context.Context, tenantID, workload, kind, name string, at int64) (StoreInfo, error)
}

func (s *SQLStore) lockStore(ctx context.Context, tx *sql.Tx, tenantID, workload, kind, name string) (StoreInfo, error) {
	return scanStore(tx.QueryRowContext(ctx, s.q("SELECT "+storeCols+" FROM stores WHERE tenant_id=? AND workload=? AND kind=? AND name=?"+s.forUpdate()),
		tenantID, workload, kind, name))
}

func (s *SQLStore) RejournalBegin(ctx context.Context, tenantID, workload, kind, name, inc string) (string, error) {
	stale := ""
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.lockStore(ctx, tx, tenantID, workload, kind, name)
		if err != nil {
			return err
		}
		if st.Retired == nil {
			return errStoreNotRetired
		}
		stale = st.rejournalInc
		if stale != "" {
			if _, err := tx.ExecContext(ctx, s.q("DELETE FROM store_entries WHERE incarnation=?"), stale); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE stores SET rejournal_inc=?, rejournal_head=0 WHERE tenant_id=? AND workload=? AND kind=? AND name=?"),
			inc, tenantID, workload, kind, name)
		return err
	})
	return stale, err
}

func (s *SQLStore) RejournalAppend(ctx context.Context, tenantID, workload, kind, name, inc string, entries []storeEntryIn,
	seal func(seq int64, data []byte) ([]byte, error)) (int64, error) {
	var head int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		st, err := s.lockStore(ctx, tx, tenantID, workload, kind, name)
		if err != nil {
			return err
		}
		if st.rejournalInc == "" || st.rejournalInc != inc {
			return errStoreConflict
		}
		head = st.rejournalHead
		for _, e := range entries {
			head++
			sealed, err := seal(head, e.Data)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.q("INSERT INTO store_entries (incarnation, seq, ckey, size, data) VALUES (?,?,?,?,?)"),
				inc, head, e.CKey, len(e.Data), sealed); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE stores SET rejournal_head=? WHERE tenant_id=? AND workload=? AND kind=? AND name=?"),
			head, tenantID, workload, kind, name)
		return err
	})
	return head, err
}

func (s *SQLStore) RejournalCommit(ctx context.Context, tenantID, workload, kind, name, inc string, maxBytes, now int64) (string, StoreInfo, error) {
	var old string
	var st StoreInfo
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		st, err = s.lockStore(ctx, tx, tenantID, workload, kind, name)
		if err != nil {
			return err
		}
		if st.rejournalInc == "" || st.rejournalInc != inc {
			return errStoreConflict
		}
		var n, size int64
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*), COALESCE(SUM(size), 0) FROM store_entries WHERE incarnation=?"), inc).Scan(&n, &size); err != nil {
			return err
		}
		if size > maxBytes {
			return errStoreFull
		}
		old = st.Incarnation
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM store_entries WHERE incarnation=?"), old); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE stores SET incarnation=?, head=?, entries=?, bytes=?, updated_at=?,
			retired_seq=0, retired_at=0, retired_host='', journal_purged_at=0, journal_pinned_at=?, rejournal_inc='', rejournal_head=0,
			degraded_seq=0, degraded_error='', degraded_host='', degraded_at=0, degraded_workload=''
			WHERE tenant_id=? AND workload=? AND kind=? AND name=?`),
			inc, st.rejournalHead, n, size, now, now, tenantID, workload, kind, name); err != nil {
			return err
		}
		st, err = s.lockStore(ctx, tx, tenantID, workload, kind, name)
		return err
	})
	return old, st, err
}

func (s *SQLStore) SetJournalPinned(ctx context.Context, tenantID, workload, kind, name string, at int64) (StoreInfo, error) {
	var st StoreInfo
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockStore(ctx, tx, tenantID, workload, kind, name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE stores SET journal_pinned_at=? WHERE tenant_id=? AND workload=? AND kind=? AND name=?"),
			at, tenantID, workload, kind, name); err != nil {
			return err
		}
		var err error
		st, err = s.lockStore(ctx, tx, tenantID, workload, kind, name)
		return err
	})
	return st, err
}
