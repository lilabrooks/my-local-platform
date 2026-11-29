//go:build integration && unix

package dbmcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

const semanticsView = "semantics_rows"

// The MCP and the independent native reader see the same six IDs. Only the
// fixture owner creates data or grants access. Keep these cases on the real
// stdio executable so they also cover driver conversion and JSON output.
func TestDemoCrossEngineSemantics(t *testing.T) {
	for _, target := range demoCatalog(t).Targets {
		t.Run(target.Engine, func(t *testing.T) {
			if target.Engine == "mongodb" {
				checkMongoSemantics(t, target)
			} else {
				checkSQLSemantics(t, target)
			}
		})
	}
}

func semanticsClient(t *testing.T, target *Target, fields []string) *stdioClient {
	t.Helper()
	scoped := *target
	scoped.Objects = map[string][]string{semanticsView: fields}
	cmd := exec.Command("../../../../bin/mlp-db-mcp", "--catalog", writeFixtureCatalog(t, []*Target{&scoped}))
	// pgx can decode timestamptz in the process's local zone. Make the
	// offset checked below reproducible across laptops and CI runners.
	cmd.Env = append(os.Environ(), "TZ=UTC")
	return connectTestClient(t, cmd)
}

func checkSemanticResult(t *testing.T, got, want any) {
	t.Helper()
	expected, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	checkJSON(t, got, string(expected))
}

func checkSemanticDenial(t *testing.T, err error) {
	t.Helper()
	if code, _ := publicError(t.Context(), err); code != "denied" {
		t.Fatalf("expected native permission denial, got %v", err)
	}
}

func semanticsSQL(t *testing.T, client *stdioClient, target *Target, query string) []any {
	t.Helper()
	return client.call(t, target.Name, "run_sql", document{"target": target.Name, "database": target.Database, "sql": query}, true)["rows"].([]any)
}

func checkSQLSemantics(t *testing.T, target *Target) {
	t.Helper()
	owner := newBaselineObserver(t, t.Context(), target)
	f := &boundaryFixture{target: target, sql: owner.db}
	instantType, wallType, instantExpr := "TIMESTAMPTZ", "TIMESTAMP", "to_timestamp(1730611800 + 3600 * (id - 1))"
	sessionID, grantee := "pg_backend_pid()", "meter_reader"
	mysql := target.Engine == "mysql"
	if mysql {
		instantType, wallType, instantExpr = "TIMESTAMP", "DATETIME", "FROM_UNIXTIME(1730611800 + 3600 * (id - 1))"
		sessionID, grantee = "CONNECTION_ID()", "'meter_reader'@'%'"
	}
	f.exec(t, "CREATE TABLE semantics_samples (id INT PRIMARY KEY, label VARCHAR(32), instant_at "+instantType+" NULL, wall_time "+wallType+")")
	t.Cleanup(func() { f.cleanupSQL(t, "DROP TABLE semantics_samples") })
	f.exec(t, "INSERT INTO semantics_samples (id,label) VALUES (1,'cafe'),(2,'Cafe'),(3,'café'),(4,'cafe '),(5,NULL),(6,NULL)")
	f.exec(t, "UPDATE semantics_samples SET instant_at="+instantExpr+", wall_time='2024-11-03 01:30:00' WHERE id <= 2")
	f.exec(t, "CREATE VIEW semantics_rows AS SELECT id,label,instant_at,wall_time,"+sessionID+" AS session_id FROM semantics_samples")
	t.Cleanup(func() { f.cleanupSQL(t, "DROP VIEW semantics_rows") })
	f.exec(t, "GRANT SELECT ON semantics_rows TO "+grantee)
	t.Cleanup(func() { f.cleanupSQL(t, "REVOKE SELECT ON semantics_rows FROM "+grantee) })
	reader, err := openSQL(target, "semantics-native")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	reader.SetMaxOpenConns(1)
	for _, query := range []string{"SELECT id FROM semantics_samples", "UPDATE semantics_samples SET label=label WHERE id=0"} {
		_, err := reader.ExecContext(t.Context(), query)
		checkSemanticDenial(t, err)
	}
	client := semanticsClient(t, target, []string{"id", "label", "instant_at", "wall_time", "session_id"})

	equal, ordered, groups := []int{1}, []int{5, 6, 2, 1, 4, 3}, []int{1, 1, 1, 1, 2}
	order := "label ASC NULLS FIRST, id ASC"
	nativeOrder := order
	if mysql {
		equal, ordered, groups = []int{1, 2, 3}, []int{5, 6, 1, 2, 3, 4}, []int{1, 2, 3}
		nativeOrder = "label ASC, id ASC" // MySQL places NULL first on ascending sorts.
	}
	for _, tc := range []struct {
		query, native string
		want          []int
	}{
		{"SELECT id FROM semantics_rows WHERE label='cafe' ORDER BY id", "", equal},
		{"SELECT id FROM semantics_rows WHERE label='cafe ' ORDER BY id", "", []int{4}},
		{"SELECT COUNT(*) AS n FROM semantics_rows GROUP BY label ORDER BY n", "", groups},
		{"SELECT id FROM semantics_rows ORDER BY " + order, "SELECT id FROM semantics_rows ORDER BY " + nativeOrder, ordered},
	} {
		t.Run(tc.query, func(t *testing.T) {
			native := tc.native
			if native == "" {
				native = tc.query
			}
			checkSemanticResult(t, nativeSemanticInts(t, reader, native), tc.want)
			var wantRows [][]int
			for _, value := range tc.want {
				wantRows = append(wantRows, []int{value})
			}
			checkSemanticResult(t, semanticsSQL(t, client, target, tc.query), wantRows)
		})
	}
	checkSemanticResult(t, nativeSemanticInts(t, reader, "SELECT id FROM semantics_rows WHERE label IS NULL ORDER BY id"), []int{5, 6})
	checkSemanticResult(t, semanticsSQL(t, client, target, "SELECT id,label FROM semantics_rows WHERE id >= 5 ORDER BY id"), [][]any{{5, nil}, {6, nil}})
	refused := document{"target": target.Name, "database": target.Database, "sql": "SELECT id FROM semantics_rows WHERE label IS NULL"}
	client.call(t, target.Name, "run_sql", refused, false)

	checkSQLClock(t, reader, target, client)
	checkBoundaryAudit(t, client, semanticsView)
	if mysql {
		t.Run("new_session_defaults", func(t *testing.T) { checkMySQLZoneDefaults(t, f, target) })
	}
}

func nativeSemanticInts(t *testing.T, reader *sql.DB, query string) []int {
	t.Helper()
	rows, err := reader.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var results []int
	for rows.Next() {
		var value int
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		results = append(results, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return results
}

func checkSQLClock(t *testing.T, reader *sql.DB, target *Target, client *stdioClient) {
	t.Helper()
	settings := "SELECT current_setting('server_version'), current_setting('TimeZone'), datcollate FROM pg_database WHERE datname=current_database()"
	columns := "SELECT column_name,data_type,COALESCE(collation_name,'(default)') FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='semantics_rows' ORDER BY ordinal_position"
	epoch := "CAST(EXTRACT(EPOCH FROM instant_at) AS BIGINT)"
	local := "to_char(instant_at AT TIME ZONE 'America/New_York','YYYY-MM-DD HH24:MI:SS')"
	suffix := "+00:00"
	if target.Engine == "mysql" {
		settings = "SELECT VERSION(),CONCAT(@@session.time_zone,'/',@@system_time_zone),@@collation_database"
		columns = "SELECT column_name,data_type,COALESCE(collation_name,'(none)') FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='semantics_rows' ORDER BY ordinal_position"
		epoch = "UNIX_TIMESTAMP(instant_at)"
		local = "DATE_FORMAT(CONVERT_TZ(instant_at,'+00:00','America/New_York'),'%Y-%m-%d %H:%i:%s')"
		suffix = ""
	}
	var version, zone, collation string
	if err := reader.QueryRowContext(t.Context(), settings).Scan(&version, &zone, &collation); err != nil {
		t.Fatal(err)
	}
	t.Logf("server=%s, native session zone=%s, database collation=%s", version, zone, collation)
	rows, err := reader.QueryContext(t.Context(), columns)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, typ, coll string
		if err := rows.Scan(&name, &typ, &coll); err != nil {
			t.Fatal(err)
		}
		t.Logf("view field %s: %s %s", name, typ, coll)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// A native epoch control distinguishes instants even on the fall-back
	// hour. This conversion uses the server's IANA zone data.
	for i, wantEpoch := range []int64{1730611800, 1730615400} {
		var unix int64
		var newYork string
		query := fmt.Sprintf("SELECT %s,%s FROM semantics_rows WHERE id=%d", epoch, local, i+1)
		if err := reader.QueryRowContext(t.Context(), query).Scan(&unix, &newYork); err != nil || unix != wantEpoch || newYork != "2024-11-03 01:30:00" {
			t.Fatalf("native id=%d: epoch=%d local=%q error=%v", i+1, unix, newYork, err)
		}
	}
	checkPooledTimes(t, client, target, []string{"2024-11-03T05:30:00" + suffix, "2024-11-03T06:30:00" + suffix})
}

func checkPooledTimes(t *testing.T, client *stdioClient, target *Target, expected []string) {
	t.Helper()
	var firstID float64
	for pass := 1; pass <= 2; pass++ {
		rows := semanticsSQL(t, client, target, "SELECT id,instant_at,wall_time,session_id FROM semantics_rows WHERE id <= 2 ORDER BY id")
		if len(rows) != 2 {
			t.Fatalf("expected both DST instants, got %v", rows)
		}
		for i, instant := range expected {
			row := rows[i].([]any)
			if len(row) != 4 {
				t.Fatalf("unexpected time projection %v", row)
			}
			id, ok := row[3].(float64)
			if !ok || id <= 0 {
				t.Fatalf("invalid database session ID %v", row[3])
			}
			if pass == 1 && i == 0 {
				firstID = id
			}
			checkSemanticResult(t, row, []any{i + 1, instant, "2024-11-03T01:30:00", firstID})
		}
	}
	t.Logf("both time projections used database session %.0f", firstID)
}

// Only new connections inherit a changed MySQL default. Each phase opens a
// fresh native reader and MCP process. Restore the standalone fixture even
// if a comparison fails; the baseline above used its original settings.
func checkMySQLZoneDefaults(t *testing.T, f *boundaryFixture, target *Target) {
	t.Helper()
	var original string
	if err := f.sql.QueryRowContext(t.Context(), "SELECT @@global.time_zone").Scan(&original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := f.sql.ExecContext(ctx, "SET GLOBAL time_zone=?", original); err != nil {
			t.Error(err)
			return
		}
		var restored string
		if err := f.sql.QueryRowContext(ctx, "SELECT @@global.time_zone").Scan(&restored); err != nil || restored != original {
			t.Errorf("restore MySQL time_zone: got %q want %q (%v)", restored, original, err)
		}
	})
	for _, tc := range []struct {
		zone string
		want []string
	}{
		{"America/New_York", []string{"2024-11-03T01:30:00", "2024-11-03T01:30:00"}},
		{"+00:00", []string{"2024-11-03T05:30:00", "2024-11-03T06:30:00"}},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			if _, err := f.sql.ExecContext(t.Context(), "SET GLOBAL time_zone=?", tc.zone); err != nil {
				t.Fatal(err)
			}
			reader, err := openSQL(target, "semantics-native-zone")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			for i, want := range tc.want {
				var zone, rendered string
				var viewEpoch int64
				query := "SELECT @@session.time_zone, DATE_FORMAT(instant_at,'%Y-%m-%dT%H:%i:%s'), UNIX_TIMESTAMP(instant_at) FROM semantics_rows WHERE id=?"
				err := reader.QueryRowContext(t.Context(), query, i+1).Scan(&zone, &rendered, &viewEpoch)
				if err != nil || zone != tc.zone || rendered != want {
					t.Fatalf("native id=%d zone=%s time=%s (%v)", i+1, zone, rendered, err)
				}
				// Record what this view returns across the repeated hour;
				// the independent epoch check above runs in the UTC session.
				t.Logf("id=%d zone=%s native time=%s view UNIX_TIMESTAMP=%d", i+1, zone, rendered, viewEpoch)
			}
			client := semanticsClient(t, target, []string{"id", "instant_at", "wall_time", "session_id"})
			checkPooledTimes(t, client, target, tc.want)
			checkBoundaryAudit(t, client, semanticsView)
		})
	}
}
