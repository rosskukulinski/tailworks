package mgmt

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"time"
)

// Store statement metrics (metrics_sli.go: tw.platform.store.op.duration
// and tw.platform.store.errors). The SQL driver is wrapped at the
// database/sql/driver level, so every statement of sqlstore*.go is timed
// and its failure counted without touching the queries. The labels are
// the statement's verb and, for the four row operations, its table.
//
// The wrapper forwards every optional driver interface database/sql
// probes for (ExecerContext, QueryerContext, ConnPrepareContext,
// ConnBeginTx, Pinger, SessionResetter, Validator, NamedValueChecker)
// and answers as database/sql would for a driver without it (ErrSkip or
// the documented default), so pgx and modernc sqlite behave as before.

// openMetered is sql.Open(driverName, dsn) with the statements metered.
func openMetered(driverName, dsn string) (*sql.DB, error) {
	probe, err := sql.Open(driverName, dsn) // only to look the driver up by name
	if err != nil {
		return nil, err
	}
	d := probe.Driver()
	probe.Close()
	var c driver.Connector
	if dc, ok := d.(driver.DriverContext); ok {
		if c, err = dc.OpenConnector(dsn); err != nil {
			return nil, err
		}
	} else {
		c = dsnConnector{dsn: dsn, d: d} // what sql.Open uses for such a driver
	}
	return sql.OpenDB(meteredConnector{c: c}), nil
}

// dsnConnector opens a connection per Connect through driver.Open, as
// database/sql does for a driver without OpenConnector (modernc sqlite).
type dsnConnector struct {
	dsn string
	d   driver.Driver
}

func (c dsnConnector) Connect(context.Context) (driver.Conn, error) { return c.d.Open(c.dsn) }
func (c dsnConnector) Driver() driver.Driver                        { return c.d }

type meteredConnector struct{ c driver.Connector }

func (c meteredConnector) Connect(ctx context.Context) (driver.Conn, error) {
	start := time.Now()
	conn, err := c.c.Connect(ctx)
	sli.storeOp("connect", "", start, err)
	if err != nil {
		return nil, err
	}
	return &meteredConn{Conn: conn}, nil
}

func (c meteredConnector) Driver() driver.Driver { return c.c.Driver() }

// Close forwards database/sql's close of the connector (DB.Close) when the
// driver's connector has one.
func (c meteredConnector) Close() error {
	if cl, ok := c.c.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

// meteredConn times every statement on one connection.
type meteredConn struct{ driver.Conn }

func (c *meteredConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	ec, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip // database/sql prepares instead
	}
	op, table := storeOpOf(query)
	start := time.Now()
	res, err := ec.ExecContext(ctx, query, args)
	sli.storeOp(op, table, start, err)
	return res, err
}

func (c *meteredConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	qc, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	op, table := storeOpOf(query)
	start := time.Now()
	rows, err := qc.QueryContext(ctx, query, args)
	sli.storeOp(op, table, start, err)
	return rows, err
}

func (c *meteredConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	start := time.Now()
	var st driver.Stmt
	var err error
	if pc, ok := c.Conn.(driver.ConnPrepareContext); ok {
		st, err = pc.PrepareContext(ctx, query)
	} else {
		st, err = c.Conn.Prepare(query)
	}
	sli.storeOp("prepare", "", start, err)
	if err != nil {
		return nil, err
	}
	op, table := storeOpOf(query)
	return &meteredStmt{Stmt: st, conn: c.Conn, op: op, table: table}, nil
}

func (c *meteredConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	start := time.Now()
	var tx driver.Tx
	var err error
	if bt, ok := c.Conn.(driver.ConnBeginTx); ok {
		tx, err = bt.BeginTx(ctx, opts)
	} else if opts.Isolation != driver.IsolationLevel(sql.LevelDefault) || opts.ReadOnly {
		err = errors.New("sql: driver does not support non-default isolation level or read-only transactions")
	} else {
		//lint:ignore SA1019 database/sql's own fallback for a driver without ConnBeginTx
		tx, err = c.Conn.Begin()
	}
	sli.storeOp("begin", "", start, err)
	if err != nil {
		return nil, err
	}
	return &meteredTx{Tx: tx}, nil
}

func (c *meteredConn) Ping(ctx context.Context) error {
	p, ok := c.Conn.(driver.Pinger)
	if !ok {
		return nil
	}
	start := time.Now()
	err := p.Ping(ctx)
	sli.storeOp("ping", "", start, err)
	return err
}

func (c *meteredConn) ResetSession(ctx context.Context) error {
	if sr, ok := c.Conn.(driver.SessionResetter); ok {
		return sr.ResetSession(ctx)
	}
	return nil
}

func (c *meteredConn) IsValid() bool {
	if v, ok := c.Conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *meteredConn) CheckNamedValue(nv *driver.NamedValue) error {
	if nvc, ok := c.Conn.(driver.NamedValueChecker); ok {
		return nvc.CheckNamedValue(nv)
	}
	return driver.ErrSkip // database/sql's default conversion
}

// meteredTx times the commit or rollback.
type meteredTx struct{ driver.Tx }

func (t *meteredTx) Commit() error {
	start := time.Now()
	err := t.Tx.Commit()
	sli.storeOp("commit", "", start, err)
	return err
}

func (t *meteredTx) Rollback() error {
	start := time.Now()
	err := t.Tx.Rollback()
	sli.storeOp("rollback", "", start, err)
	return err
}

// meteredStmt times the executions of a prepared statement (database/sql
// prepares only when a driver skips ExecContext/QueryContext; neither
// driver here does, so this is for completeness).
type meteredStmt struct {
	driver.Stmt
	conn      driver.Conn
	op, table string
}

func (s *meteredStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	var res driver.Result
	var err error
	if sc, ok := s.Stmt.(driver.StmtExecContext); ok {
		res, err = sc.ExecContext(ctx, args)
	} else if vals, verr := plainValues(args); verr != nil {
		err = verr
	} else {
		//lint:ignore SA1019 database/sql's own fallback for a statement without StmtExecContext
		res, err = s.Stmt.Exec(vals)
	}
	sli.storeOp(s.op, s.table, start, err)
	return res, err
}

func (s *meteredStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	var rows driver.Rows
	var err error
	if sc, ok := s.Stmt.(driver.StmtQueryContext); ok {
		rows, err = sc.QueryContext(ctx, args)
	} else if vals, verr := plainValues(args); verr != nil {
		err = verr
	} else {
		//lint:ignore SA1019 database/sql's own fallback for a statement without StmtQueryContext
		rows, err = s.Stmt.Query(vals)
	}
	sli.storeOp(s.op, s.table, start, err)
	return rows, err
}

// CheckNamedValue asks the statement, then the connection, as
// database/sql would; ErrSkip means its default conversion.
func (s *meteredStmt) CheckNamedValue(nv *driver.NamedValue) error {
	if nvc, ok := s.Stmt.(driver.NamedValueChecker); ok {
		return nvc.CheckNamedValue(nv)
	}
	if nvc, ok := s.conn.(driver.NamedValueChecker); ok {
		return nvc.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

// plainValues is database/sql's namedValueToValue: positional values only.
func plainValues(named []driver.NamedValue) ([]driver.Value, error) {
	vals := make([]driver.Value, len(named))
	for i, nv := range named {
		if nv.Name != "" {
			return nil, errors.New("sql: driver does not support the use of Named Parameters")
		}
		vals[i] = nv.Value
	}
	return vals, nil
}

// storeOpOf names a statement for the metric labels: its first keyword,
// lower-cased, and for insert/update/delete/select the table it names
// ("" when it starts with a subquery or the verb has none). The label set
// is bounded by the schema, not by the statements' parameters.
func storeOpOf(query string) (op, table string) {
	q := strings.TrimLeft(query, " \t\r\n")
	i := 0
	for i < len(q) && isSQLWordByte(q[i]) {
		i++
	}
	if i == 0 || i > 16 {
		return "other", ""
	}
	op = strings.ToLower(q[:i])
	rest := q[i:]
	switch op {
	case "insert":
		table = sqlWordAfter(rest, "into")
	case "update":
		table = sqlFirstWord(rest)
	case "delete", "select":
		table = sqlWordAfter(rest, "from")
	}
	return op, table
}

func isSQLWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// sqlFirstWord is the first identifier of s ("" if s starts with
// something else, such as a parenthesis).
func sqlFirstWord(s string) string {
	s = strings.TrimLeft(s, " \t\r\n")
	i := 0
	for i < len(s) && isSQLWordByte(s[i]) {
		i++
	}
	if i == 0 || i > 48 {
		return ""
	}
	return strings.ToLower(s[:i])
}

// sqlWordAfter is the identifier following the first whole-word, any-case
// occurrence of kw in s outside parentheses (so a subquery's FROM, or
// EXTRACT(epoch FROM …), names no table).
func sqlWordAfter(s, kw string) string {
	lower := strings.ToLower(s)
	depth := 0
	for i := 0; i < len(lower); i++ {
		switch lower[i] {
		case '(':
			depth++
			continue
		case ')':
			depth--
			continue
		}
		if depth != 0 || !strings.HasPrefix(lower[i:], kw) {
			continue
		}
		end := i + len(kw)
		before := i == 0 || !isSQLWordByte(lower[i-1])
		after := end == len(lower) || !isSQLWordByte(lower[end])
		if before && after {
			return sqlFirstWord(s[end:])
		}
	}
	return ""
}
