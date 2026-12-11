package mgmt

// `tw kv key …` on a namespace handed over to replicated DO storage
// (ADR-060 I.22). Its journal in mgmt is retired, so mgmt can't fold it;
// the namespace's own Store object on the workload's host answers instead
// (hostd /v1/store-admin, like `tw d1`, the kind's adminOps in
// hostd/gen/js/kv.js). mgmt still validates every key, value, expiration
// and metadata first, with the same rules as the journal path (kv.go), and
// audits writes. The workload has to be running.

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
)

// kvReplicated reports whether the namespace was handed over (its
// journal is retired).
func (m *Mgmt) kvReplicated(ctx context.Context, tenantID, workload, name string) (StoreInfo, bool, error) {
	st, err := m.GetStore(ctx, tenantID, workload, kvwire.Kind, name)
	if err != nil {
		return StoreInfo{}, false, err
	}
	return st, st.Retired != nil, nil
}

// kvHolder runs a KV admin op on the namespace's Store object and decodes
// its answer into out.
func (m *Mgmt) kvHolder(ctx context.Context, tenantID, workload, name, action string, arg, out any) error {
	b, _ := json.Marshal(arg)
	ans, _, err := m.storeAdmin(ctx, tenantID, workload, kvwire.Kind, name, action, b)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(ans, out)
}

// listKVHolder is ListKV through the holder.
func (m *Mgmt) listKVHolder(ctx context.Context, tenantID, workload, name, prefix, after string, limit int) (KVKeyPage, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	var r struct {
		Keys []struct {
			Name       string `json:"name"`
			Expiration int64  `json:"expiration"`
			Metadata   string `json:"metadata"`
		} `json:"keys"`
		More bool `json:"more"`
	}
	if err := m.kvHolder(ctx, tenantID, workload, name, "list", map[string]any{"prefix": prefix, "after": after, "limit": limit}, &r); err != nil {
		return KVKeyPage{}, err
	}
	out := KVKeyPage{Keys: make([]KVKey, 0, len(r.Keys)), ListComplete: !r.More}
	for _, k := range r.Keys {
		out.Keys = append(out.Keys, kvKeyOf(kvwire.Item{Key: k.Name, Expiration: k.Expiration, Metadata: k.Metadata}))
	}
	if r.More && len(r.Keys) > 0 {
		out.Cursor = base64.RawURLEncoding.EncodeToString([]byte(r.Keys[len(r.Keys)-1].Name))
	}
	return out, nil
}

// getKVHolder is GetKV through the holder.
func (m *Mgmt) getKVHolder(ctx context.Context, tenantID, workload, name, key string) (KVValue, error) {
	var r struct {
		Found      bool   `json:"found"`
		Value      string `json:"value"`
		Expiration int64  `json:"expiration"`
		Metadata   string `json:"metadata"`
	}
	if err := m.kvHolder(ctx, tenantID, workload, name, "get", map[string]any{"key": key}, &r); err != nil {
		return KVValue{}, err
	}
	if !r.Found {
		return KVValue{}, errf(404, "not_found", "KV namespace %s has no such key", name)
	}
	v, err := base64.StdEncoding.DecodeString(r.Value)
	if err != nil {
		return KVValue{}, errf(503, "store_unavailable", "the namespace's host answered a malformed value")
	}
	k := kvKeyOf(kvwire.Item{Key: key, Expiration: r.Expiration, Metadata: r.Metadata})
	return KVValue{Name: key, Value: v, Expiration: k.Expiration, Metadata: k.Metadata}, nil
}

// putKVHolder writes one validated value through the holder.
func (m *Mgmt) putKVHolder(ctx context.Context, st StoreInfo, tenantID, workload, name, by string, h kvwire.Header, value []byte) error {
	arg := map[string]any{"key": h.Key, "value": base64.StdEncoding.EncodeToString(value), "expiration": h.Expiration, "metadata": h.Metadata}
	if err := m.kvHolder(ctx, tenantID, workload, name, "put", arg, nil); err != nil {
		return err
	}
	m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "kv_put", ActingFor: by},
		map[string]any{"workload": st.Workload, "kind": kvwire.Kind, "name": name, "incarnation": st.Incarnation, "replicated": true, "by": by})
	return nil
}

// deleteKVHolder deletes one key through the holder.
func (m *Mgmt) deleteKVHolder(ctx context.Context, st StoreInfo, tenantID, workload, name, key, by string) error {
	if err := m.kvHolder(ctx, tenantID, workload, name, "delete", map[string]any{"key": key}, nil); err != nil {
		return err
	}
	m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "kv_delete", ActingFor: by},
		map[string]any{"workload": st.Workload, "kind": kvwire.Kind, "name": name, "incarnation": st.Incarnation, "replicated": true, "by": by})
	return nil
}
