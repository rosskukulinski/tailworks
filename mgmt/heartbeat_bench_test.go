package mgmt

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// BenchmarkHeartbeat (issue #898, audit finding A-03) is the control
// plane's steady-state load: N registered hosts, each running D
// deployments whose leases it holds, heartbeating through
// Server.TailnetHandler as hostd does. One op is one host's tick:
// PUT /v1/hosts/{id}/status, then GET /v1/hosts/{id}/assignments either
// every time ("changed": a host whose assignments changed) or only when
// the heartbeat's assignmentsVersion differs from the last one listed
// ("unchanged": the steady state; a mgmt that reports no version is
// listed every tick, as hostd did before the version existed).
//
// It reports the store statements per op (stmts/op, counted at the SQL
// driver), the transactions (tx/op), the assignment listings (lists/op)
// and the p99 latency (p99-ms), on SQLite and, with TW_TEST_POSTGRES_DSN
// set, on Postgres. docs/limits.md "Control plane" cites its results;
// `make bench` runs it.
//
// limits.md#control-plane-heartbeats
func BenchmarkHeartbeat(b *testing.B) {
	backends := []string{"sqlite"}
	if os.Getenv("TW_TEST_POSTGRES_DSN") != "" {
		backends = append(backends, "postgres")
	}
	for _, backend := range backends {
		for _, c := range []struct{ hosts, deps int }{{100, 1}, {100, 10}, {100, 50}, {1000, 10}} {
			b.Run(fmt.Sprintf("%s/hosts=%d/deps=%d", backend, c.hosts, c.deps), func(b *testing.B) {
				// One environment per size, closed before the next: the
				// Postgres ones share a database (a fresh schema each).
				e := newHBEnv(b, backend, c.hosts, c.deps)
				defer e.close()
				modes := []string{"unchanged", "changed"}
				if c.hosts >= 1000 {
					modes = modes[:1] // the host count's effect; the listing is the other sizes'
				}
				for _, mode := range modes {
					b.Run(mode, func(b *testing.B) { e.run(b, mode) })
				}
			})
		}
	}
}

// hbEnv is one seeded control plane: a store (its statements counted),
// an Mgmt behind TailnetHandler and the hosts' heartbeat bodies.
type hbEnv struct {
	m       *Mgmt
	store   *SQLStore
	h       http.Handler
	counter *stmtCounter
	hosts   []hbHost
	closers []func()
}

type hbHost struct {
	id, addr string
	body     []byte // the heartbeat body: D active deployments, their leases
	last     string // the assignmentsVersion of the last listing ("" = none)
}

func newHBEnv(b *testing.B, backend string, hosts, deps int) *hbEnv {
	b.Helper()
	ctx := context.Background()
	e := &hbEnv{counter: &stmtCounter{}}
	dir := b.TempDir()
	switch backend {
	case "sqlite":
		path := filepath.Join(dir, "mgmt.db")
		s, err := OpenStore(ctx, path)
		if err != nil {
			b.Fatal(err)
		}
		e.store = s
		e.countStatements(b, benchDSNConnector{dsn: "file:" + path + benchSQLitePragmas, d: s.db.Driver()}, 1)
	case "postgres":
		dsn := os.Getenv("TW_TEST_POSTGRES_DSN")
		s, err := OpenStore(ctx, dsn)
		if err != nil {
			b.Fatal(err)
		}
		e.store = s
		// Fresh schema, as storesUnderTest does.
		for _, stmt := range []string{"DROP SCHEMA public CASCADE", "CREATE SCHEMA public"} {
			if err := s.rawExec(ctx, stmt); err != nil {
				b.Fatal(err)
			}
		}
		if err := s.migrate(ctx); err != nil {
			b.Fatal(err)
		}
		pgDSN, maxConns := takeMaxConns(dsn)
		dc, ok := s.db.Driver().(driver.DriverContext)
		if !ok {
			b.Fatal("pgx driver has no OpenConnector")
		}
		c, err := dc.OpenConnector(withSessionLimits(pgDSN))
		if err != nil {
			b.Fatal(err)
		}
		e.countStatements(b, c, maxConns)
	default:
		b.Fatalf("backend %q", backend)
	}
	e.closers = append(e.closers, func() { e.store.Close() })
	cust, err := OpenFileCustody(filepath.Join(dir, "custody"))
	if err != nil {
		b.Fatal(err)
	}
	m, err := New(Config{Store: e.store, Custody: cust, IDSecret: bytes.Repeat([]byte{7}, 32), ReapInterval: time.Hour,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		b.Fatal(err)
	}
	if err := m.Start(); err != nil {
		b.Fatal(err)
	}
	e.m = m
	e.closers = append(e.closers, m.Close)
	nodes := map[string]string{} // remote addr → node ID
	whois := func(ctx context.Context, addr string) (WhoIsInfo, error) {
		n, ok := nodes[addr]
		if !ok {
			return WhoIsInfo{}, errors.New("unknown")
		}
		return WhoIsInfo{NodeID: n, Tags: []string{HostTag}, Login: "tagged-devices"}, nil
	}
	srv := &Server{M: m}
	e.h = srv.TailnetHandler(whois, srv.Handler())

	// Seed: one tenant, N live hosts, D deployments per host with the
	// lease held by the host, as after N×D deploys.
	if err := e.store.CreateTenant(ctx, Tenant{ID: "tn", Tailnet: "t.ts.net", MintMode: "oauth", RegistrationsPerMinute: 200, MaxObjects: 1000, CreatedAt: time.Now().UnixMilli()}); err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < hosts; i++ {
		id := fmt.Sprintf("h%04d", i)
		addr := fmt.Sprintf("100.64.%d.%d:1", i>>8, i&255)
		nodes[addr] = "n" + id
		if err := e.store.UpsertHost(ctx, Host{ID: id, NodeID: "n" + id, CapacityNodes: 100, Tiers: []string{"workerd"}, LastSeen: now.UnixMilli()}); err != nil {
			b.Fatal(err)
		}
		var leases, statuses []map[string]any
		for j := 0; j < deps; j++ {
			wl := fmt.Sprintf("w%d", j)
			dep := Deployment{ID: fmt.Sprintf("dp_%s_%d", id, j), TenantID: "tn", Workload: id + "-" + wl, HostID: id,
				Namespaces: []ClassConfig{{Class: "A", Tags: []string{"tag:a"}}}, Bundle: []byte{1}, Epoch: 1, Fence: true,
				CreatedAt: now.UnixMilli() + int64(j)}
			if err := e.store.CreateDeployment(ctx, dep); err != nil {
				b.Fatal(err)
			}
			l, err := e.store.AcquireLease(ctx, LeaseName("tn", dep.Workload), id, NamespaceLeaseTTL, now)
			if err != nil {
				b.Fatal(err)
			}
			leases = append(leases, map[string]any{"namespace": l.Name, "epoch": l.Epoch})
			statuses = append(statuses, map[string]any{"deploymentID": dep.ID, "status": "active"})
		}
		if leases == nil {
			leases, statuses = []map[string]any{}, []map[string]any{}
		}
		body, _ := json.Marshal(map[string]any{"liveNodes": deps, "workloads": deps, "leases": leases, "deployments": statuses,
			"containers": []any{}, "usage": map[string]any{"nodes": deps}})
		e.hosts = append(e.hosts, hbHost{id: id, addr: addr, body: body})
	}
	return e
}

// countStatements replaces the store's *sql.DB with one whose driver
// counts statements, opened through connector c as openSQL opened it.
func (e *hbEnv) countStatements(b *testing.B, c driver.Connector, maxConns int) {
	db := sql.OpenDB(benchConnector{c: c, n: e.counter})
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	if err := db.PingContext(context.Background()); err != nil {
		b.Fatal(err)
	}
	old := e.store.db
	e.store.db = db
	old.Close()
}

func (e *hbEnv) close() {
	for i := len(e.closers) - 1; i >= 0; i-- {
		e.closers[i]()
	}
}

// run is the timed loop: hosts tick round-robin.
func (e *hbEnv) run(b *testing.B, mode string) {
	for i := range e.hosts {
		e.hosts[i].last = ""
	}
	for i := range e.hosts { // warm-up: every host has heartbeated and listed once
		e.tick(b, &e.hosts[i], mode)
	}
	stmts0, txs0 := e.counter.stmts.Load(), e.counter.txs.Load()
	lat := make([]time.Duration, 0, b.N)
	lists := 0
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		if e.tick(b, &e.hosts[i%len(e.hosts)], mode) {
			lists++
		}
		lat = append(lat, time.Since(t0))
	}
	b.StopTimer()
	n := float64(b.N)
	b.ReportMetric(float64(e.counter.stmts.Load()-stmts0)/n, "stmts/op")
	b.ReportMetric(float64(e.counter.txs.Load()-txs0)/n, "tx/op")
	b.ReportMetric(float64(lists)/n, "lists/op")
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	b.ReportMetric(float64(lat[len(lat)*99/100])/1e6, "p99-ms")
}

// tick is one hostd tick for h: the heartbeat, then the assignment
// listing when the mode or the version asks for it. It reports whether
// the assignments were listed.
func (e *hbEnv) tick(b *testing.B, h *hbHost, mode string) bool {
	var resp struct {
		AssignmentsVersion string `json:"assignmentsVersion"`
	}
	e.call(b, h, "PUT", "/v1/hosts/"+h.id+"/status", h.body, &resp)
	if mode != "changed" && resp.AssignmentsVersion != "" && resp.AssignmentsVersion == h.last {
		return false
	}
	e.call(b, h, "GET", "/v1/hosts/"+h.id+"/assignments?limit=500", nil, nil)
	h.last = resp.AssignmentsVersion
	return true
}

func (e *hbEnv) call(b *testing.B, h *hbHost, method, path string, body []byte, out any) {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.RemoteAddr = h.addr
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 200 {
		b.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			b.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// benchSQLitePragmas is the query string openSQL opens a SQLite store
// with; TestBenchSQLitePragmas keeps the copy in step with sqlstore.go.
const benchSQLitePragmas = "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate"

func TestBenchSQLitePragmas(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("sqlstore.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `"`+benchSQLitePragmas+`"`) {
		t.Fatalf("sqlstore.go no longer opens SQLite with %q; update benchSQLitePragmas", benchSQLitePragmas)
	}
}

// ---- a statement-counting database/sql driver wrapper ----

type stmtCounter struct{ stmts, txs atomic.Int64 }

// benchDSNConnector opens a connection per Connect through driver.Open,
// as database/sql does for a driver without OpenConnector (modernc sqlite).
type benchDSNConnector struct {
	dsn string
	d   driver.Driver
}

func (c benchDSNConnector) Connect(context.Context) (driver.Conn, error) { return c.d.Open(c.dsn) }
func (c benchDSNConnector) Driver() driver.Driver                        { return c.d }

type benchConnector struct {
	c driver.Connector
	n *stmtCounter
}

func (c benchConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.c.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &benchConn{Conn: conn, n: c.n}, nil
}

func (c benchConnector) Driver() driver.Driver { return c.c.Driver() }

func (c benchConnector) Close() error {
	if cl, ok := c.c.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

// benchConn counts every statement: ExecContext and QueryContext on the
// connection, and the executions of prepared statements. It forwards the
// optional interfaces database/sql probes for, answering as database/sql
// would for a driver without them.
type benchConn struct {
	driver.Conn
	n *stmtCounter
}

func (c *benchConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	e, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.n.stmts.Add(1)
	return e.ExecContext(ctx, q, args)
}

func (c *benchConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	e, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.n.stmts.Add(1)
	return e.QueryContext(ctx, q, args)
}

func (c *benchConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	var st driver.Stmt
	var err error
	if p, ok := c.Conn.(driver.ConnPrepareContext); ok {
		st, err = p.PrepareContext(ctx, q)
	} else {
		st, err = c.Conn.Prepare(q)
	}
	if err != nil {
		return nil, err
	}
	return &benchStmt{Stmt: st, n: c.n}, nil
}

func (c *benchConn) Prepare(q string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), q)
}

// BeginTx, ExecContext and QueryContext need the wrapped driver's context
// variants (both drivers here have them); the pre-Go 1.8 methods are not
// called, so a driver without them is an error, not a fallback.
func (c *benchConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	c.n.txs.Add(1)
	b, ok := c.Conn.(driver.ConnBeginTx)
	if !ok {
		return nil, errors.New("bench: driver lacks ConnBeginTx")
	}
	return b.BeginTx(ctx, opts)
}

func (c *benchConn) Ping(ctx context.Context) error {
	if p, ok := c.Conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *benchConn) ResetSession(ctx context.Context) error {
	if r, ok := c.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *benchConn) IsValid() bool {
	if v, ok := c.Conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *benchConn) CheckNamedValue(v *driver.NamedValue) error {
	if cv, ok := c.Conn.(driver.NamedValueChecker); ok {
		return cv.CheckNamedValue(v)
	}
	return driver.ErrSkip
}

type benchStmt struct {
	driver.Stmt
	n *stmtCounter
}

func (s *benchStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	s.n.stmts.Add(1)
	e, ok := s.Stmt.(driver.StmtExecContext)
	if !ok {
		return nil, errors.New("bench: driver lacks StmtExecContext")
	}
	return e.ExecContext(ctx, args)
}

func (s *benchStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	s.n.stmts.Add(1)
	q, ok := s.Stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, errors.New("bench: driver lacks StmtQueryContext")
	}
	return q.QueryContext(ctx, args)
}
