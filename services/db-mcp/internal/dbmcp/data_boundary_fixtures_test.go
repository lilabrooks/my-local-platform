//go:build integration && unix

package dbmcp

import (
	"context"
	"database/sql"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/lilabrooks/my-local-platform/db-mcp/internal/fixture"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type boundaryFixture struct {
	target  *Target
	sql     *sql.DB
	mongo   *mongo.Database
	granted bool
}

func newBoundaryFixture(t *testing.T, target *Target) *boundaryFixture {
	t.Helper()
	owner := newBaselineObserver(t, t.Context(), target)
	f := &boundaryFixture{target: target, sql: owner.db}
	if target.Engine == "mongodb" {
		f.mongo = owner.mongo.Database(target.Database)
		f.mongoCommand(t, bson.D{{Key: "create", Value: "boundary_samples"}})
		t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "boundary_samples")) })
		var rows []any
		for i := 1; i <= 3; i++ {
			rows = append(rows, bson.M{"seq": i, "label": f.label(i), "private_note": "excluded note"})
		}
		base := f.mongo.Collection("boundary_samples")
		if _, err := base.InsertMany(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
		if n, err := base.CountDocuments(t.Context(), bson.M{"label": f.label(3), "private_note": "excluded note"}); err != nil || n != 1 {
			t.Fatal("owner could not verify the excluded MongoDB row and field", err)
		}
		f.mongoCommand(t, f.mongoView("create", bson.M{"$lte": 2}))
		t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "boundary_rows")) })
		f.mongoCommand(t, bson.D{{Key: "createRole", Value: "boundary_view_reader"}, {Key: "privileges", Value: bson.A{
			bson.M{"resource": bson.M{"db": target.Database, "collection": "boundary_rows"}, "actions": bson.A{"find"}},
		}}, {Key: "roles", Value: bson.A{}}})
		t.Cleanup(func() { f.cleanupMongo(t, stage("dropRole", "boundary_view_reader")) })
		f.mongoCommand(t, bson.D{{Key: "grantRolesToUser", Value: target.Username}, {Key: "roles", Value: bson.A{"boundary_view_reader"}}})
	} else {
		f.exec(t, "CREATE TABLE boundary_samples (seq INTEGER PRIMARY KEY, label VARCHAR(64), private_note VARCHAR(64))")
		t.Cleanup(func() { f.cleanupSQL(t, "DROP TABLE boundary_samples") })
		for i := 1; i <= 3; i++ {
			bind := "(?, ?, ?)"
			if target.Engine == "postgres" {
				bind = "($1, $2, $3)"
			}
			if _, err := f.sql.ExecContext(t.Context(), "INSERT INTO boundary_samples VALUES "+bind, i, f.label(i), "excluded note"); err != nil {
				t.Fatal(err)
			}
		}
		var hiddenLabel, hiddenNote string
		if err := f.sql.QueryRowContext(t.Context(), "SELECT label, private_note FROM boundary_samples WHERE seq=3").Scan(&hiddenLabel, &hiddenNote); err != nil || hiddenLabel != f.label(3) || hiddenNote != "excluded note" {
			t.Fatal("owner could not verify the excluded SQL row and field", err)
		}
		f.exec(t, f.sqlView("CREATE", "seq <= 2"))
		t.Cleanup(func() { f.cleanupSQL(t, "DROP VIEW boundary_rows") })
		grantee := "meter_reader"
		if target.Engine == "mysql" {
			grantee = "'meter_reader'@'%'"
		}
		f.exec(t, "GRANT SELECT ON boundary_rows TO "+grantee)
	}
	f.granted = true
	t.Cleanup(func() {
		if f.granted {
			f.cleanupGrant(t)
		}
	})
	return f
}

func (f *boundaryFixture) sqlView(verb, predicate string) string {
	view := "VIEW boundary_rows WITH (security_barrier=true, security_invoker=false)"
	if f.target.Engine == "mysql" {
		view = "SQL SECURITY DEFINER VIEW boundary_rows"
	}
	return verb + " " + view + " AS SELECT label FROM boundary_samples WHERE " + predicate
}

func (f *boundaryFixture) mongoView(verb string, predicate any) bson.D {
	return bson.D{{Key: verb, Value: "boundary_rows"}, {Key: "viewOn", Value: "boundary_samples"},
		{Key: "pipeline", Value: mongo.Pipeline{
			stage("$match", bson.M{"seq": predicate}), stage("$project", bson.M{"_id": 0, "label": 1}),
		}}}
}

func (f *boundaryFixture) narrow(t *testing.T) {
	t.Helper()
	if f.mongo != nil {
		f.mongoCommand(t, f.mongoView("collMod", 2))
	} else {
		f.exec(t, f.sqlView("CREATE OR REPLACE", "seq = 2"))
	}
}

func (f *boundaryFixture) revoke(t *testing.T) {
	t.Helper()
	if !f.cleanupGrant(t) {
		t.Fatal("could not revoke the test view's reader grant")
	}
	f.granted = false
}

func (f *boundaryFixture) cleanupGrant(t *testing.T) bool {
	t.Helper()
	switch f.target.Engine {
	case "postgres":
		return f.cleanupSQL(t, "REVOKE SELECT ON boundary_rows FROM meter_reader")
	case "mysql":
		return f.cleanupSQL(t, "REVOKE SELECT ON boundary_rows FROM 'meter_reader'@'%'")
	default:
		return f.cleanupMongo(t, bson.D{{Key: "revokeRolesFromUser", Value: f.target.Username}, {Key: "roles", Value: bson.A{"boundary_view_reader"}}})
	}
}

func (f *boundaryFixture) exec(t *testing.T, query string) {
	t.Helper()
	if _, err := f.sql.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}

func (f *boundaryFixture) mongoCommand(t *testing.T, cmd bson.D) {
	t.Helper()
	if err := f.mongo.RunCommand(t.Context(), cmd).Err(); err != nil {
		t.Fatal(err)
	}
}

// testing cancels t.Context before Cleanup. Keep owner-side cleanup bounded.
func (f *boundaryFixture) cleanupSQL(t *testing.T, query string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := f.sql.ExecContext(ctx, query)
	if err != nil {
		t.Errorf("fixture SQL cleanup: %v", err)
	}
	return err == nil
}

func (f *boundaryFixture) cleanupMongo(t *testing.T, cmd bson.D) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := f.mongo.RunCommand(ctx, cmd).Err()
	if err != nil {
		t.Errorf("fixture MongoDB cleanup: %v", err)
	}
	return err == nil
}

// Enable diagnostics only for this subtest. Use a fresh reader connection and
// a lookup-only marker that has never been inserted or used in owner setup.
func (f *boundaryFixture) checkDatabaseLog(t *testing.T) {
	t.Helper()
	t.Run("native log", func(t *testing.T) {
		start := time.Now().UTC()
		marker := fmt.Sprintf("lookup-only-%s-%d", f.target.Engine, start.UnixNano())
		switch f.target.Engine {
		case "postgres":
			// The shipped fixture has no role/database-specific log overrides.
			var overrides int
			err := f.sql.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_db_role_setting, unnest(setconfig) AS setting
				WHERE setrole='meter_reader'::regrole AND setdatabase=(SELECT oid FROM pg_database WHERE datname=current_database())
				AND split_part(setting,'=',1) IN ('log_min_duration_statement','log_parameter_max_length')`).Scan(&overrides)
			if err != nil || overrides != 0 {
				t.Fatal("expected the fixture reader's original log settings", err)
			}
			for _, setting := range []string{"log_min_duration_statement", "log_parameter_max_length"} {
				value := "0"
				if setting == "log_parameter_max_length" {
					value = "128"
				}
				f.exec(t, "ALTER ROLE meter_reader IN DATABASE meter_demo SET "+setting+" = "+value)
				t.Cleanup(func() { f.cleanupSQL(t, "ALTER ROLE meter_reader IN DATABASE meter_demo RESET "+setting) })
			}
		case "mysql":
			var output string
			var slow int
			var seconds float64
			err := f.sql.QueryRowContext(t.Context(), "SELECT @@global.log_output, @@global.slow_query_log, @@global.long_query_time").Scan(&output, &slow, &seconds)
			if err != nil || strings.ContainsAny(output, "';") {
				t.Fatal("could not read fixture slow-log settings", err)
			}
			t.Cleanup(func() {
				f.cleanupSQL(t, fmt.Sprintf("SET GLOBAL long_query_time = %.6f", seconds))
				f.cleanupSQL(t, fmt.Sprintf("SET GLOBAL slow_query_log = %d", slow))
				f.cleanupSQL(t, "SET GLOBAL log_output = '"+output+"'")
			})
			f.exec(t, "SET GLOBAL log_output = 'TABLE'")
			f.exec(t, "SET GLOBAL slow_query_log = ON")
			f.exec(t, "SET GLOBAL long_query_time = 0")
		case "mongodb":
			var previous bson.M
			err := f.mongo.RunCommand(t.Context(), stage("profile", -1)).Decode(&previous)
			if err != nil || previous["was"] != int32(0) || previous["filter"] != nil {
				t.Fatal("expected the fixture's original disabled profiler", err)
			}
			f.mongoCommand(t, bson.D{{Key: "profile", Value: 1}, {Key: "filter", Value: bson.M{"command.aggregate": "boundary_rows"}}})
			t.Cleanup(func() { f.cleanupMongo(t, bson.D{{Key: "profile", Value: 0}, {Key: "filter", Value: "unset"}}) })
		}
		c := boundaryClient(t, []*Target{f.target}, "boundary_rows")
		requestID := f.checkCount(t, c, f.target.Name, marker, 0)
		checkBoundaryAudit(t, c, "boundary_rows")
		switch f.target.Engine {
		case "postgres":
			project, err := fixture.Project("../../../..")
			if err != nil {
				t.Fatal(err)
			}
			// Docker returns both PostgreSQL streams. Retain only the assertion.
			out, err := exec.CommandContext(t.Context(), "docker", "logs", "--since", start.Format(time.RFC3339Nano), project+"-postgres-1").CombinedOutput()
			if err != nil || !strings.Contains(string(out), "$1 = '"+marker+"'") {
				t.Fatal("the fixture statement log did not show the bound lookup marker", err)
			}
		case "mysql":
			var matches int
			err := f.sql.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM mysql.slow_log
				WHERE user_host LIKE 'meter_reader%' AND INSTR(sql_text, ?) > 0`, marker).Scan(&matches)
			if err != nil || matches < 1 {
				t.Fatal("the reader's slow log did not contain the lookup marker", err)
			}
		case "mongodb":
			var record bson.Raw
			err := f.mongo.Collection("system.profile").FindOne(t.Context(), bson.M{"command.comment": requestID}).Decode(&record)
			if err != nil || !strings.Contains(record.String(), marker) {
				t.Fatal("the request's profiled command did not contain the lookup marker", err)
			}
		}
		t.Logf("%s diagnostic record contained the lookup value; the correlated application audit omitted it", f.target.Engine)
	})
}
