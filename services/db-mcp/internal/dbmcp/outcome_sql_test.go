package dbmcp

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

const (
	nativeMarker = "fixture-native-message"
	storedMarker = "fixture-undelivered-value"
	controlValue = "fixture-control-value"
)

// Each ordinary SELECT takes the next reply. The real sql.Rows and production
// transaction still open, scan each row, check Rows.Err and roll back.
type sqlReply struct{ queryErr, afterRow error }

type outcomeConnector struct {
	connectErr error
	replies    []sqlReply
}

func (*outcomeConnector) Driver() driver.Driver { return nil } // This connector opens directly.

func (c *outcomeConnector) Connect(context.Context) (driver.Conn, error) {
	if c.connectErr != nil {
		return nil, c.connectErr
	}
	return &outcomeConn{script: c}, nil
}

type outcomeConn struct{ script *outcomeConnector }

func (*outcomeConn) Close() error { return nil }
func (*outcomeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected fixture prepare")
}
func (*outcomeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("expected read-only transaction")
}
func (*outcomeConn) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if !opts.ReadOnly {
		return nil, errors.New("expected read-only transaction")
	}
	return outcomeTx{}, nil
}

type outcomeTx struct{}

func (outcomeTx) Commit() error   { return errors.New("unexpected fixture commit") }
func (outcomeTx) Rollback() error { return nil }

func (*outcomeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if !strings.HasPrefix(query, "SELECT set_config(") && !strings.HasPrefix(query, "SET SESSION ") {
		return nil, errors.New("unexpected fixture setup")
	}
	return driver.RowsAffected(0), nil
}

func (c *outcomeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case query == "SELECT CONNECTION_ID(), @@server_uuid":
		return &outcomeRows{columns: []string{"id", "uuid"}, row: []driver.Value{int64(1), "fixture-server"}}, nil
	case strings.HasSuffix(query, " LIMIT 0"):
		return &outcomeRows{columns: []string{"state"}}, nil
	case !strings.Contains(query, "readings") || len(c.script.replies) == 0:
		return nil, errors.New("unexpected fixture query")
	}
	reply := c.script.replies[0]
	c.script.replies = c.script.replies[1:]
	if reply.queryErr != nil {
		return nil, reply.queryErr
	}
	value := controlValue
	if reply.afterRow != nil {
		value = storedMarker
	}
	return &outcomeRows{columns: []string{"station"}, row: []driver.Value{value}, afterRow: reply.afterRow}, nil
}

type outcomeRows struct {
	columns  []string
	row      []driver.Value
	afterRow error
}

func (r *outcomeRows) Columns() []string                   { return r.columns }
func (*outcomeRows) Close() error                          { return nil }
func (*outcomeRows) ColumnTypeDatabaseTypeName(int) string { return "VARCHAR" }
func (r *outcomeRows) Next(v []driver.Value) error {
	if r.row != nil {
		copy(v, r.row)
		r.row = nil
		return nil
	}
	if r.afterRow != nil {
		return r.afterRow
	}
	return io.EOF
}

func installOutcomePool(t *testing.T, tools *Tools, target *Target, pool *pooledTarget) {
	t.Helper()
	_, key, err := poolSettings(target, tools.pools.macKey)
	if err != nil {
		t.Fatal(err)
	}
	pool.key = key
	expiry := time.NewTimer(poolLifetime)
	tools.pools.targets[target.Name] = &targetPool{current: pool, expiry: expiry, expiresAt: time.Now().Add(poolLifetime)}
}

func installOutcomeSQL(t *testing.T, tools *Tools, target *Target, connectErr error, replies ...sqlReply) {
	t.Helper()
	db := sql.OpenDB(&outcomeConnector{connectErr: connectErr, replies: replies})
	db.SetMaxOpenConns(1)
	installOutcomePool(t, tools, target, &pooledTarget{data: db})
}

// InstallSignedOutcomeFixture supplies the external pilot test with a
// database/sql double. It exists only in the test build of this package.
func InstallSignedOutcomeFixture(t *testing.T, tools *Tools, target *Target) {
	t.Helper()
	serverError := func(code uint16) error { return &mysql.MySQLError{Number: code, Message: nativeMarker} }
	installOutcomeSQL(t, tools, target, nil,
		sqlReply{afterRow: serverError(1712)}, sqlReply{}, sqlReply{queryErr: serverError(1142)},
		sqlReply{queryErr: serverError(1054)}, sqlReply{queryErr: serverError(3024)},
		sqlReply{queryErr: context.Canceled}, sqlReply{queryErr: serverError(1040)}, sqlReply{})
}
