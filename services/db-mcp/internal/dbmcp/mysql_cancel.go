package dbmcp

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Both entry points issue 128-bit hexadecimal request IDs. Generate the SQL
// comment exclusively from integers while keeping it identical to the audit ID.
func mysqlStatementTag(rid string) (string, error) {
	if len(rid) == 32 {
		high, hiErr := strconv.ParseUint(rid[:16], 16, 64)
		low, loErr := strconv.ParseUint(rid[16:], 16, 64)
		if hiErr == nil && loErr == nil {
			return fmt.Sprintf("/*meter-mcp/%016x%016x*/ ", high, low), nil
		}
	}
	return "", errors.New("invalid internal request ID")
}

func (h *pooledTarget) readMySQL(caller context.Context, data *sql.Conn, rid string, stmt statement, explain bool) (document, error) {
	tag, err := mysqlStatementTag(rid)
	if err != nil {
		return nil, err
	}
	stmt.tag = tag
	var id uint64
	var server string
	err = data.QueryRowContext(caller, "SELECT CONNECTION_ID(), @@server_uuid").Scan(&id, &server)
	if err != nil {
		return nil, err
	}
	seconds := strconv.Itoa(int(queryTimeout / time.Second))
	_, err = data.ExecContext(caller, "SET SESSION max_execution_time="+strconv.FormatInt(queryTimeout.Milliseconds(), 10)+", SESSION lock_wait_timeout="+seconds+", SESSION innodb_lock_wait_timeout="+seconds)
	if err != nil {
		return nil, err
	}

	// Canceling the Go driver's context would close the socket while MySQL can
	// still be executing. Let the server timer or the same-reader control stop it.
	// A type probe can consume part of the caller's budget before the final
	// query starts. Give that last statement its own full native fallback.
	work, stopWork := context.WithTimeout(context.WithoutCancel(caller), 2*queryTimeout+2*time.Second)
	defer stopWork()
	done, joined := make(chan struct{}), make(chan struct{})
	stopWatch := context.AfterFunc(caller, func() {
		defer close(joined)
		h.interruptMySQL(done, id, server, stmt.tag)
	})
	result, err := readTransaction(work, caller, data, "mysql", rid, stmt, explain)
	close(done)
	if !stopWatch() {
		<-joined
	}
	if cause := caller.Err(); cause != nil {
		// Never give a connection targeted by a late interrupt to another read.
		_ = data.Raw(func(any) error { return driver.ErrBadConn })
		return nil, cause
	}
	return result, err
}

// Only interrupt this reader's observed statement on the same server. The data
// connection stays checked out until this watcher exits. If control cannot
// confirm ownership or reach MySQL, the native deadline remains in force.
func (h *pooledTarget) interruptMySQL(done <-chan struct{}, id uint64, server, tag string) {
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	ctrl, err := h.control.Conn(ctx)
	if err != nil {
		return
	}
	defer func() { _ = ctrl.Close() }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		default:
		}
		var matches int
		err = ctrl.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.processlist WHERE id=? AND @@server_uuid=? AND LOCATE(?,info)=1", id, server, tag).Scan(&matches)
		if err != nil {
			return
		}
		if matches == 1 {
			_, _ = ctrl.ExecContext(ctx, "KILL QUERY "+strconv.FormatUint(id, 10))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-tick.C:
		}
	}
}
