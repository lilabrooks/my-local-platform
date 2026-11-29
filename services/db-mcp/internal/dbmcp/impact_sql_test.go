//go:build integration && unix

package dbmcp

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

// These counters include other sessions on the disposable server. PostgreSQL
// publishes cumulative database stats asynchronously.
func (f *impactFixture) tempCounters(t *testing.T, ctx context.Context) map[string]int64 {
	t.Helper()
	keys := [2]string{"temp_files", "temp_bytes"}
	query := "SELECT temp_files,temp_bytes FROM pg_stat_database WHERE datname=current_database()"
	if f.target.Engine == "mysql" {
		keys = [2]string{"internal_tmp_tables", "internal_disk_tmp_tables"}
		query = `SELECT (SELECT variable_value FROM performance_schema.global_status WHERE variable_name='Created_tmp_tables'),
			(SELECT variable_value FROM performance_schema.global_status WHERE variable_name='Created_tmp_disk_tables')`
	}
	var first, second int64
	if err := f.sql.QueryRowContext(ctx, query).Scan(&first, &second); err != nil {
		t.Fatal(err)
	}
	return map[string]int64{keys[0]: first, keys[1]: second}
}

func (f *impactFixture) sqlSessionID(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()
	query := "SELECT pg_backend_pid()"
	if f.target.Engine == "mysql" {
		query = "SELECT PS_CURRENT_THREAD_ID()"
	}
	var id int
	if err := db.QueryRowContext(ctx, query).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

type impactUpdate struct {
	WriteUS int64 `json:"app_write_us"`
	ReadUS  int64 `json:"app_readback_us"`
	Tick    int   `json:"committed_tick"`
}

func (f *impactFixture) timedUpdate(ctx context.Context) (impactUpdate, error) {
	start := time.Now()
	if err := f.writeTick(ctx, false); err != nil {
		return impactUpdate{}, err
	}
	written := time.Now()
	tick, err := f.readTick(ctx)
	return impactUpdate{written.Sub(start).Microseconds(), time.Since(written).Microseconds(), tick}, err
}

func (f *impactFixture) sqlEvidence(t *testing.T, appID int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, q := range f.queries() {
		params, _ := q.args["params"].([]any)
		stmt, err := compileSQL(f.target, q.args["sql"].(string), params, RowLimit)
		if err != nil {
			t.Fatal(err)
		}
		f.explainSQL(t, ctx, q.name, stmt.text, stmt.args)
		if q.name == "materialized" {
			if stmt.mysqlTypeQuery == "" {
				t.Fatal("missing MySQL predicate preflight")
			}
			f.explainSQL(t, ctx, "materialized_type_probe", stmt.mysqlTypeQuery, nil)
		}
	}
	migrator := newBaselineObserver(t, ctx, f.target)
	ddlID := f.sqlSessionID(t, ctx, migrator.db)
	f.measureDDL(t, ctx, migrator.db, ddlID, 0, appID)
	f.exec(t, "ALTER TABLE impact_events DROP COLUMN impact_probe")

	maintenance := func() int64 {
		var value int64
		query := "SELECT n_dead_tup FROM pg_stat_all_tables WHERE relname='impact_low'"
		if f.target.Engine == "postgres" {
			f.exec(t, "VACUUM impact_low")
		} else {
			query = "SELECT count FROM information_schema.innodb_metrics WHERE name='trx_rseg_history_len'"
		}
		if err := f.sql.QueryRowContext(ctx, query).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := maintenance()
	tickBefore, err := f.readTick(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gate := impactQuery{"gate", "run_sql", document{"target": f.target.Name, "database": f.target.Database, "sql": "SELECT id FROM impact_gate"}, "rows", "[[17]]"}
	read := f.startRead(ctx, gate)
	readerID := f.activeReader(t, ctx)
	if f.target.Engine == "postgres" {
		var relations string
		err := f.sql.QueryRowContext(ctx, `SELECT string_agg(c.relname,',' ORDER BY c.relname) FROM pg_locks l JOIN pg_class c ON c.oid=l.relation WHERE l.pid=$1 AND l.granted AND c.relkind IN ('r','p') AND c.relname LIKE 'impact_%'`, readerID).Scan(&relations)
		if err != nil || !strings.Contains(relations, "impact_low") {
			t.Fatal("partition read lock", relations, err)
		}
		impactLog(t, f.target.Engine, "reader_relation_locks", relations)
	}
	control, err := f.timedUpdate(ctx)
	if err != nil || control.Tick != tickBefore+1 {
		t.Fatal("update beside reader", control, err)
	}
	impactLog(t, f.target.Engine, "application_beside_reader", control)
	during := maintenance()
	queued := f.measureDDL(t, ctx, migrator.db, ddlID, readerID, appID)
	if queued.Tick != control.Tick+1 {
		t.Fatal("update behind migration did not commit", queued)
	}
	r := <-read
	result := f.client.checkResult(t, f.target.Name, gate.tool, "ok", r.result, r.err)
	checkJSON(t, result["rows"], gate.want)
	f.exec(t, "ALTER TABLE impact_events DROP COLUMN impact_probe")
	after := maintenance()
	metric := "vacuum_estimated_dead_rows"
	if f.target.Engine == "mysql" {
		metric = "innodb_history_list_length"
	}
	impactLog(t, f.target.Engine, metric, document{"before": before, "during": during, "after": after})
}

func (f *impactFixture) explainSQL(t *testing.T, ctx context.Context, name, query string, args []any) {
	t.Helper()
	prefix := "EXPLAIN (ANALYZE,BUFFERS,FORMAT TEXT) "
	if f.target.Engine == "mysql" {
		prefix = "EXPLAIN ANALYZE FORMAT=TREE "
	}
	rows, err := f.sql.QueryContext(ctx, prefix+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, strings.Split(strings.TrimSpace(line), "\n")...)
	}
	if err := rows.Err(); err != nil || len(plan) == 0 {
		t.Fatal("owner plan", err)
	}
	impactLog(t, f.target.Engine, "plan_"+name, document{"compiled": query, "plan": plan})
}

func (f *impactFixture) activeReader(t *testing.T, ctx context.Context) int {
	t.Helper()
	query := `SELECT pid FROM pg_stat_activity WHERE usename='meter_reader' AND state='active'
		AND query LIKE '%impact_gate%' AND backend_xmin IS NOT NULL AND wait_event='PgSleep'`
	if f.target.Engine == "mysql" {
		query = `SELECT thread_id FROM performance_schema.threads WHERE processlist_user='meter_reader'
			AND processlist_info LIKE '%impact_gate%' AND processlist_state='User sleep'`
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var id int
		err := f.sql.QueryRowContext(ctx, query).Scan(&id)
		if err == nil {
			return id
		}
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("observer did not find the reader inside the one-row fixture view")
	return 0
}

// The first result identifies the migration waiting on the MCP reader. The
// second identifies the app waiting on that migration (Postgres), or its
// pending write lock on that same table (MySQL).
func (f *impactFixture) migrationLocks(ctx context.Context, ddlID, readerID, appID int) (bool, bool, error) {
	query := "SELECT EXISTS(SELECT FROM pg_locks WHERE pid=$1 AND NOT granted), false"
	args := []any{ddlID}
	if readerID != 0 {
		query = "SELECT $2::int=ANY(pg_blocking_pids($1)), $1::int=ANY(pg_blocking_pids($3))"
		args = append(args, readerID, appID)
	}
	if f.target.Engine == "mysql" {
		query = `SELECT EXISTS(SELECT 1 FROM performance_schema.metadata_locks WHERE owner_thread_id=? AND lock_status='PENDING'
			AND lock_type='EXCLUSIVE' AND object_schema=DATABASE() AND object_name='impact_events'), false`
		if readerID != 0 {
			query = `SELECT EXISTS(SELECT 1 FROM performance_schema.metadata_locks w JOIN performance_schema.metadata_locks r
				ON w.object_type=r.object_type AND w.object_schema=r.object_schema AND w.object_name=r.object_name
				WHERE w.owner_thread_id=? AND r.owner_thread_id=? AND w.lock_status='PENDING' AND w.lock_type='EXCLUSIVE'
				AND r.lock_status='GRANTED' AND r.lock_type='SHARED_READ' AND w.object_schema=DATABASE() AND w.object_name='impact_events'),
				EXISTS(SELECT 1 FROM performance_schema.metadata_locks WHERE owner_thread_id=? AND lock_status='PENDING'
				AND lock_type='SHARED_WRITE' AND object_schema=DATABASE() AND object_name='impact_events')`
		}
	}
	var ddlWaiting, appWaiting bool
	err := f.sql.QueryRowContext(ctx, query, args...).Scan(&ddlWaiting, &appWaiting)
	return ddlWaiting, appWaiting, err
}

func (f *impactFixture) measureDDL(t *testing.T, ctx context.Context, db *sql.DB, ddlID, readerID, appID int) impactUpdate {
	t.Helper()
	var elapsed time.Duration
	var ddlErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		start := time.Now()
		_, ddlErr = db.ExecContext(ctx, "ALTER TABLE impact_events ADD COLUMN impact_probe INT")
		elapsed = time.Since(start)
	}()
	defer func() { <-done }()
	var appDone chan struct{}
	var update impactUpdate
	var updateErr error
	defer func() {
		if appDone != nil {
			<-appDone
		}
	}()
	var firstConfirmed, lastProbeStart time.Time
	samples, blocked, chain := 0, 0, 0
	var samplerSawWait bool
	for {
		select {
		case <-done:
			if ddlErr != nil {
				t.Fatal(ddlErr)
			}
			result := document{"with_reader": readerID != 0, "elapsed_us": elapsed.Microseconds(), "observations": samples, "blocked_observations": blocked, "observed_wait_lower_us": max(int64(0), lastProbeStart.Sub(firstConfirmed).Microseconds())}
			if readerID != 0 {
				if appDone == nil || chain == 0 || !samplerSawWait {
					t.Fatal("missing reader, migration and application lock evidence", blocked, chain, samplerSawWait)
				}
				<-appDone
				if updateErr != nil {
					t.Fatal(updateErr)
				}
				result["queued_application"] = update
				result["chain_observations"] = chain
				result["cohort_sampler_saw_app_wait"] = samplerSawWait
			}
			impactLog(t, f.target.Engine, "migration", result)
			return update
		default:
		}
		probeStart := time.Now()
		waiting, appWaiting, err := f.migrationLocks(ctx, ddlID, readerID, appID)
		if err != nil {
			t.Fatal(err)
		}
		samples++
		if waiting {
			if firstConfirmed.IsZero() {
				firstConfirmed = time.Now()
			}
			lastProbeStart = probeStart
			blocked++
			if readerID != 0 && blocked == 2 {
				appDone = make(chan struct{})
				go func() {
					defer close(appDone)
					update, updateErr = f.timedUpdate(ctx)
				}()
			}
			if appWaiting {
				chain++
				if !samplerSawWait {
					samplerSawWait, err = f.appLockPending(ctx, appID)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
}
