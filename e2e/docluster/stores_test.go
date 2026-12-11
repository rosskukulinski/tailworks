//go:build e2edocluster

package docluster

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
)

// storesBundle is an app with a D1 database and a KV namespace bound
// through workerd's own bindings, and no Durable Object class of its own.
func (e *twEnv) storesBundle() string {
	e.t.Helper()
	app := filepath.Join(e.dir, "stores-app")
	os.MkdirAll(filepath.Join(app, "src"), 0o755)
	os.WriteFile(filepath.Join(app, "tailworks.jsonc"), []byte(`{"name": "kv", "tailnet": {"tags": ["tag:ttest"]}}`), 0o644)
	os.WriteFile(filepath.Join(app, "wrangler.jsonc"), []byte(`{"name": "kv", "main": "src/index.js", "compatibility_date": "2026-04-01",
  "d1_databases": [{"binding": "DB", "database_name": "notes", "database_id": "00000000-0000-4000-8000-0000000000d1"}],
  "kv_namespaces": [{"binding": "CACHE", "id": "cache"}],
  "r2_buckets": [{"binding": "FILES", "bucket_name": "files"}]}`), 0o644)
	os.WriteFile(filepath.Join(app, "src", "index.js"), []byte(`export default { async fetch(req, env) {
  const u = new URL(req.url);
  try {
    if (u.pathname === "/stateless") return Response.json({ ok: true });
    if (u.pathname === "/d1add") {
      const r = await env.DB.prepare("INSERT INTO notes (body) VALUES (?)").bind(u.searchParams.get("body")).run();
      return Response.json({ id: r.meta.last_row_id });
    }
    if (u.pathname === "/r2put") {
      await env.FILES.put(u.searchParams.get("k"), u.searchParams.get("v"));
      return Response.json({ ok: true });
    }
    if (u.pathname === "/kvput") {
      await env.CACHE.put(u.searchParams.get("k"), u.searchParams.get("v"));
      return Response.json({ ok: true });
    }
    const { results } = await env.DB.prepare("SELECT id, body, r, at FROM notes ORDER BY id").all();
    const kv = {};
    for (const k of (await env.CACHE.list()).keys) kv[k.name] = await env.CACHE.get(k.name);
    const r2 = {};
    for (const o of (await env.FILES.list()).objects) r2[o.key] = await (await env.FILES.get(o.key)).text();
    return Response.json({ notes: results, kv, r2 });
  } catch (e) { return Response.json({ error: String(e.message) }, { status: 500 }); }
} };`), 0o644)
	files, err := hostdtest.Build(app, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(hostdtest.MustTar(files))
}

// storesDump is what the app's /dump answers.
type storesDump struct {
	Notes []map[string]any  `json:"notes"`
	KV    map[string]string `json:"kv"`
	R2    map[string]string `json:"r2"`
	Error string            `json:"error"`
}

func (e *twEnv) storesGet(host, pathQuery string, out any) error {
	r, err := e.cl.Get("http://" + host + pathQuery)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 {
		return fmt.Errorf("%s: %d %s", pathQuery, r.StatusCode, b)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// d1 runs one statement through mgmt's operator API (on the lease holder).
func (e *twEnv) d1(sql string) {
	e.t.Helper()
	q := map[string]any{"sql": sql}
	waitFor(e.t, e, 60*time.Second, "d1 "+sql, func() bool {
		st, _ := e.do("POST", "/v1/tenants/"+e.tenant+"/workloads/kv/d1/notes/query", map[string]any{"queries": []any{q}}, nil)
		return st == 200
	})
}

// storeInfo is mgmt's record of one of the app's stores.
type storeInfo struct {
	Head            int64
	Retired         *struct{ Seq, At int64 }
	JournalPinnedAt int64
}

func (e *twEnv) storeInfo(kind, name string) storeInfo {
	e.t.Helper()
	var st storeInfo
	if code, b := e.do("GET", "/v1/tenants/"+e.tenant+"/workloads/kv/stores/"+kind+"/"+name, nil, &st); code != 200 {
		e.t.Fatalf("store %s/%s: %d %s", kind, name, code, b)
	}
	return st
}

// d1Export is `tw d1 export` of the database.
func (e *twEnv) d1Export() string {
	e.t.Helper()
	st, b := e.do("GET", "/v1/tenants/"+e.tenant+"/workloads/kv/d1/notes/export", nil, nil)
	if st != 200 {
		e.t.Fatalf("d1 export: %d %s", st, b)
	}
	return string(b)
}

// TestStoresReplicated is ADR-060 V.10 (T.28): a workload's D1 database
// and KV namespace, written through workerd's bindings while the
// workload's DO storage is replicated, come back exactly after a move to
// another host and after that host is killed. "Exactly" is the point: the
// rows default to random() and CURRENT_TIMESTAMP, which a rebuild from
// mgmt's statement journal evaluates again (ADR-060 T.9), so only a
// restore from the bucket keeps them.
func TestStoresReplicated(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "stores")
	e := newTwEnv(t, rf, "stores")
	rf.bucket(t, "stores-r2")
	e.r2Bucket = "stores-r2" // R2 blobs follow the workload between hosts
	e.startHost("h1", false)
	e.startHost("h2", false)
	bundle := e.storesBundle()

	deployTo := func(host string, replace bool) twDeployment {
		t.Helper()
		var d twDeployment
		waitFor(t, e, 90*time.Second, "deploy to "+host, func() bool {
			st, _ := e.do("POST", "/v1/deployments", map[string]any{"tenantID": e.tenant, "workload": "kv", "bundle": bundle, "host": host, "replace": replace}, &d)
			return st == 202
		})
		d = e.waitActive(d.DeploymentID, 90*time.Second)
		waitFor(t, e, 30*time.Second, "kv replicated on "+host, func() bool {
			r := e.deployment(d.DeploymentID).DOReplication
			return r != nil && r.State == "replicated"
		})
		return d
	}
	d1 := deployTo("h1", false)
	e.d1("CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL, r INTEGER DEFAULT (random()), at TEXT DEFAULT (strftime('%Y-%m-%d %H:%M:%f','now')))")
	for i := 0; i < 20; i++ {
		waitFor(t, e, 30*time.Second, "d1 insert", func() bool {
			return e.storesGet(d1.Endpoint.MagicDNS, fmt.Sprintf("/d1add?body=n%02d", i), nil) == nil
		})
		waitFor(t, e, 30*time.Second, "kv put", func() bool {
			return e.storesGet(d1.Endpoint.MagicDNS, fmt.Sprintf("/kvput?k=k%02d&v=v%02d", i, i), nil) == nil
		})
		if i < 5 {
			waitFor(t, e, 30*time.Second, "r2 put", func() bool {
				return e.storesGet(d1.Endpoint.MagicDNS, fmt.Sprintf("/r2put?k=f%02d&v=body%02d", i, i), nil) == nil
			})
		}
	}
	var want storesDump
	if err := e.storesGet(d1.Endpoint.MagicDNS, "/dump", &want); err != nil || len(want.Notes) != 20 || len(want.KV) != 20 || len(want.R2) != 5 {
		t.Fatalf("dump on h1: %+v %v", want, err)
	}
	wantSQL := e.d1Export()

	// ADR-060 step 3: both stores handed over to replicated DO storage, and
	// the writes after that never reached mgmt's journal.
	retired := map[string]storeInfo{}
	for _, st := range [][2]string{{"d1", "notes"}, {"kv", "cache"}, {"r2", "files"}} {
		var si storeInfo
		waitFor(t, e, 30*time.Second, st[0]+" store handed over", func() bool { si = e.storeInfo(st[0], st[1]); return si.Retired != nil })
		if si.Head != si.Retired.Seq || si.Head > 2 { // the first write journals (it creates the store), then it hands over
			t.Errorf("%s/%s: journal head %d, retired at %d: the writes after the first went to mgmt's journal", st[0], st[1], si.Head, si.Retired.Seq)
		}
		retired[st[0]] = si
		t.Logf("%s/%s handed over at journal seq %d; head still %d after 20 writes", st[0], st[1], si.Retired.Seq, si.Head)
	}

	// ADR-060 step 4: `tw kv key …` on the handed-over namespace goes to
	// its Store object on the workload's host (mgmt's journal is retired).
	kvAPI := "/v1/tenants/" + e.tenant + "/workloads/kv/stores/kv/cache"
	var keys struct {
		Keys         []struct{ Name string }
		ListComplete bool
	}
	if code, b := e.do("GET", kvAPI+"/keys", nil, &keys); code != 200 || len(keys.Keys) != 20 || !keys.ListComplete {
		t.Fatalf("tw kv key list on the replicated namespace: %d %s (%d keys)", code, b, len(keys.Keys))
	}
	var val struct{ Value []byte }
	if code, b := e.do("GET", kvAPI+"/value?key=k03", nil, &val); code != 200 || string(val.Value) != "v03" {
		t.Fatalf("tw kv key get k03: %d %s", code, b)
	}
	if code, b := e.do("PUT", kvAPI+"/value?key=admin", map[string]any{"value": []byte("from-admin")}, nil); code != 200 {
		t.Fatalf("tw kv key put: %d %s", code, b)
	}
	var seen storesDump
	if err := e.storesGet(d1.Endpoint.MagicDNS, "/dump", &seen); err != nil || seen.KV["admin"] != "from-admin" {
		t.Fatalf("the app doesn't see the admin's put: %v %v", seen.KV["admin"], err)
	}
	if code, b := e.do("DELETE", kvAPI+"/value?key=admin", nil, nil); code/100 != 2 {
		t.Fatalf("tw kv key delete: %d %s", code, b)
	}
	if code, _ := e.do("GET", kvAPI+"/value?key=admin", nil, nil); code != 404 {
		t.Fatalf("after delete, get admin: %d, want 404", code)
	}
	if si := e.storeInfo("kv", "cache"); si.Head != retired["kv"].Head {
		t.Fatalf("the admin writes went to mgmt's journal: head %d, was %d", si.Head, retired["kv"].Head)
	}
	t.Logf("tw kv key list/get/put/delete on the replicated namespace work through its host; mgmt's journal untouched")

	// ADR-060 step 5a: the R2 index handed over too, and mgmt's two readers
	// of it (tw r2 object ls, the blob sweep's question) ask its host.
	r2API := "/v1/tenants/" + e.tenant + "/workloads/kv/stores/r2/files"
	var objs struct{ Items []struct{ Key string } }
	if code, b := e.do("GET", r2API+"/objects", nil, &objs); code != 200 || len(objs.Items) != 5 || objs.Items[0].Key != "f00" {
		t.Fatalf("tw r2 object ls on the replicated index: %d %s", code, b)
	}
	var refs struct{ Referenced []string }
	fake := strings.Repeat("0", 32)
	if code, b := e.do("POST", r2API+"/referenced", map[string]any{"ids": []string{fake}}, &refs); code != 200 || len(refs.Referenced) != 0 {
		t.Fatalf("referenced blobs on the replicated index: %d %s", code, b)
	}
	t.Logf("tw r2 object ls (%d objects) and the sweep's question work through the index's host", len(objs.Items))
	t.Logf("h1: %d D1 rows, %d KV keys; export %d bytes", len(want.Notes), len(want.KV), len(wantSQL))

	check := func(where string, d twDeployment) {
		t.Helper()
		var got storesDump
		took := waitFor(t, e, 90*time.Second, "dump on "+where, func() bool {
			return e.storesGet(d.Endpoint.MagicDNS, "/dump", &got) == nil && len(got.Notes) > 0
		})
		if !reflect.DeepEqual(got.Notes, want.Notes) {
			t.Errorf("%s: D1 rows differ from h1's (a rebuild from mgmt's journal re-evaluates random() and the timestamp):\n got %v\nwant %v", where, got.Notes, want.Notes)
		}
		if !reflect.DeepEqual(got.R2, want.R2) {
			t.Errorf("%s: R2 objects differ:\n got %v\nwant %v", where, got.R2, want.R2)
		}
		if !reflect.DeepEqual(got.KV, want.KV) {
			t.Errorf("%s: KV differs:\n got %v\nwant %v", where, got.KV, want.KV)
		}
		if sql := e.d1Export(); sql != wantSQL {
			t.Errorf("%s: d1 export differs from h1's (%d vs %d bytes)", where, len(sql), len(wantSQL))
		}
		t.Logf("%s: answered %s after it was active; %d D1 rows and %d KV keys identical to h1's: %v",
			where, took.Round(time.Millisecond), len(got.Notes), len(got.KV), !t.Failed())
	}

	// A planned move (--replace): h1 hands its objects off as it stops.
	d2 := deployTo("h2", true)
	check("h2 after --replace", d2)

	// h2 is lost (SIGKILL, hostd and workerd). The workload has no DO class
	// of its own, so mgmt doesn't fail it over by itself yet (ADR-060
	// REC.11a step 3a); the operator redeploys it once the lease expires.
	e.mu.Lock()
	p := e.procs["h2"]
	delete(e.procs, "h2")
	e.mu.Unlock()
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	<-p.done
	d3 := deployTo("h1", false)
	check("h1 after h2 was killed", d3)
	for kind, was := range retired {
		if now := e.storeInfo(kind, map[string]string{"d1": "notes", "kv": "cache", "r2": "files"}[kind]); now.Head != was.Head {
			t.Errorf("%s: journal head moved from %d to %d after hand-over", kind, was.Head, now.Head)
		}
	}

	// ADR-060 I.13a: `tw store recover --from-journal` rebuilds a store
	// from the journal mgmt retired at the hand-over. Both handed over at
	// seq 1: D1 then held only its table (no rows), KV only k00. R2 is
	// left alone.
	for _, kn := range [][2]string{{"d1", "notes"}, {"kv", "cache"}} {
		if code, b := e.do("POST", "/v1/tenants/"+e.tenant+"/workloads/kv/stores/"+kn[0]+"/"+kn[1]+"/recover", map[string]any{}, nil); code != 200 {
			t.Fatalf("recover %s/%s: %d %s", kn[0], kn[1], code, b)
		}
	}
	var rec storesDump
	if err := e.storesGet(d3.Endpoint.MagicDNS, "/dump", &rec); err != nil || len(rec.Notes) != 0 ||
		!reflect.DeepEqual(rec.KV, map[string]string{"k00": "v00"}) || !reflect.DeepEqual(rec.R2, want.R2) {
		t.Fatalf("after recover: %d D1 rows, KV %v, R2 %d objects (%v); want 0 rows, KV {k00:v00}, R2 unchanged", len(rec.Notes), rec.KV, len(rec.R2), err)
	}
	if err := e.storesGet(d3.Endpoint.MagicDNS, "/kvput?k=after&v=1", nil); err != nil {
		t.Fatalf("write after recover: %v", err)
	}
	t.Logf("recovered D1 and KV from their retired journals: back to the hand-over (0 rows, {k00}), and writable")

	// A host without the bucket (forced there) must refuse the stores
	// rather than serve an old or empty copy (ADR-060 I.12).
	e.startHost("h3", true)
	var d4 twDeployment
	waitFor(t, e, 90*time.Second, "forced deploy to h3", func() bool {
		st, _ := e.do("POST", "/v1/deployments", map[string]any{"tenantID": e.tenant, "workload": "kv", "bundle": bundle, "host": "h3", "replace": true, "forceTakeover": true}, &d4)
		return st == 202
	})
	d4 = e.waitActive(d4.DeploymentID, 90*time.Second)
	var refused error
	waitFor(t, e, 60*time.Second, "h3 answers", func() bool {
		var got storesDump
		refused = e.storesGet(d4.Endpoint.MagicDNS, "/dump", &got)
		return refused != nil || got.Error != ""
	})
	if refused == nil || !strings.Contains(refused.Error(), "store_replicated") {
		t.Fatalf("h3 (no bucket) served the stores or failed otherwise: %v", refused)
	}
	t.Logf("h3 (no bucket, forced): refused: %.160s", refused)

	// ADR-060 I.13, the way back before turning the bucket off: on a host
	// with the bucket, `tw store rejournal` rebuilds mgmt's journals from
	// the live copies and pins them; a host without the bucket then serves
	// the stores from mgmt's journal.
	d5 := deployTo("h1", true)
	for i := 0; i < 3; i++ { // rows for D1's snapshot to carry (random() and timestamp included)
		waitFor(t, e, 30*time.Second, "d1 insert on h1", func() bool {
			return e.storesGet(d5.Endpoint.MagicDNS, fmt.Sprintf("/d1add?body=r%d", i), nil) == nil
		})
	}
	var live storesDump
	if err := e.storesGet(d5.Endpoint.MagicDNS, "/dump", &live); err != nil {
		t.Fatalf("dump on h1 before the rebuild: %v", err)
	}
	for _, kn := range [][2]string{{"d1", "notes"}, {"kv", "cache"}, {"r2", "files"}} {
		if code, b := e.do("POST", "/v1/tenants/"+e.tenant+"/workloads/kv/stores/"+kn[0]+"/"+kn[1]+"/rejournal", map[string]any{}, nil); code != 200 {
			t.Fatalf("rejournal %s/%s: %d %s", kn[0], kn[1], code, b)
		}
		if si := e.storeInfo(kn[0], kn[1]); si.Retired != nil || si.JournalPinnedAt == 0 {
			t.Fatalf("%s/%s after rejournal: retired %v, pinned %d", kn[0], kn[1], si.Retired, si.JournalPinnedAt)
		}
	}
	before := e.storeInfo("kv", "cache").Head
	if err := e.storesGet(d5.Endpoint.MagicDNS, "/kvput?k=pinned&v=1", nil); err != nil {
		t.Fatalf("write after rejournal: %v", err)
	}
	if after := e.storeInfo("kv", "cache").Head; after != before+1 {
		t.Fatalf("a write after rejournal didn't reach mgmt's journal: head %d -> %d", before, after)
	}
	live.KV["pinned"] = "1"
	t.Logf("rejournaled D1, KV and R2 on h1: journaled again and pinned; new writes reach mgmt's journal")

	var d6 twDeployment
	waitFor(t, e, 90*time.Second, "forced deploy to h3 again", func() bool {
		st, _ := e.do("POST", "/v1/deployments", map[string]any{"tenantID": e.tenant, "workload": "kv", "bundle": bundle, "host": "h3", "replace": true, "forceTakeover": true}, &d6)
		return st == 202
	})
	d6 = e.waitActive(d6.DeploymentID, 90*time.Second)
	var on3 storesDump
	waitFor(t, e, 90*time.Second, "h3 serves the rejournaled stores", func() bool {
		return e.storesGet(d6.Endpoint.MagicDNS, "/dump", &on3) == nil && on3.KV != nil
	})
	if len(live.Notes) != 3 {
		t.Fatalf("h1 before the rebuild: %d D1 rows, want 3", len(live.Notes))
	}
	if !reflect.DeepEqual(on3.KV, live.KV) || !reflect.DeepEqual(on3.R2, live.R2) || !reflect.DeepEqual(on3.Notes, live.Notes) {
		t.Fatalf("h3 (no bucket) after rejournal: KV %v R2 %v %d rows; want KV %v R2 %v %d rows", on3.KV, on3.R2, len(on3.Notes), live.KV, live.R2, len(live.Notes))
	}
	t.Logf("h3 (no bucket) serves the rejournaled stores from mgmt's journal: KV %d keys, R2 %d objects, D1 %d rows", len(on3.KV), len(on3.R2), len(on3.Notes))
}
