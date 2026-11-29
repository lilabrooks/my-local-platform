//go:build integration && unix

package dbmcp

import (
	"os/exec"
	"testing"
)

// Every fourth reading is NULL. The remaining values repeat, so id breaks ties
// before LIMIT. Swapping the output names separates input NULLs from alias NULLs.
func TestDemoNullOrdering(t *testing.T) {
	for _, target := range demoCatalog(t).Targets {
		if target.Engine == "mongodb" {
			continue
		}
		t.Run(target.Engine, func(t *testing.T) {
			f := &boundaryFixture{target: target, sql: newBaselineObserver(t, t.Context(), target).db}
			f.exec(t, `CREATE VIEW null_order_rows AS SELECT sequence_no AS id,
				CASE WHEN MOD(sequence_no, 4) = 0 THEN NULL ELSE MOD(sequence_no, 3) END AS reading
				FROM meter_events WHERE sequence_no <= 10`)
			t.Cleanup(func() { f.cleanupSQL(t, "DROP VIEW null_order_rows") })
			grantee := "meter_reader"
			if target.Engine == "mysql" {
				grantee = "'meter_reader'@'%'"
			}
			f.exec(t, "GRANT SELECT ON null_order_rows TO "+grantee)
			t.Cleanup(func() { f.cleanupSQL(t, "REVOKE SELECT ON null_order_rows FROM "+grantee) })
			scoped := *target
			scoped.Objects = map[string][]string{"null_order_rows": {"id", "reading"}}
			client := connectTestClient(t, exec.Command("../../../../bin/mlp-db-mcp", "--catalog", writeFixtureCatalog(t, []*Target{&scoped})))
			for _, tc := range []struct{ columns, order, rows string }{
				{"id", "ORDER BY reading ASC NULLS FIRST, id ASC LIMIT 3", "[[4],[8],[3]]"},
				{"id", "ORDER BY reading DESC NULLS LAST, id DESC LIMIT 3", "[[5],[2],[10]]"},
				{"id", "ORDER BY reading ASC NULLS LAST, id ASC LIMIT 3", "[[3],[6],[9]]"},
				{"id", "ORDER BY reading DESC NULLS FIRST, id DESC LIMIT 3", "[[8],[4],[5]]"},
				{"id AS reading, reading AS orig", "ORDER BY reading ASC NULLS FIRST LIMIT 5", "[[1,1],[2,2],[3,0],[4,null],[5,2]]"},
				{"id AS reading, reading AS orig", "ORDER BY reading ASC NULLS LAST LIMIT 5", "[[1,1],[2,2],[3,0],[4,null],[5,2]]"},
				{"id AS reading, reading AS orig", "ORDER BY reading DESC NULLS FIRST LIMIT 5", "[[10,1],[9,0],[8,null],[7,1],[6,0]]"},
				{"id AS reading, reading AS orig", "ORDER BY reading DESC NULLS LAST LIMIT 5", "[[10,1],[9,0],[8,null],[7,1],[6,0]]"},
				{"reading AS Id, id AS orig", "ORDER BY iD DESC NULLS FIRST, orig ASC LIMIT 3", "[[null,4],[null,8],[2,2]]"},
				{"reading AS bucket, COUNT(*) AS reading", "GROUP BY reading ORDER BY reading ASC NULLS LAST, bucket ASC NULLS FIRST LIMIT 3", "[[null,2],[2,2],[0,3]]"},
				{"reading AS n, reading AS N", "ORDER BY n DESC NULLS FIRST LIMIT 3", "[[null,null],[null,null],[2,2]]"},
			} {
				t.Run(tc.columns+" "+tc.order, func(t *testing.T) {
					query := "SELECT " + tc.columns + " FROM null_order_rows " + tc.order
					body := client.call(t, scoped.Name, "run_sql", document{"target": scoped.Name, "database": scoped.Database, "sql": query}, true)
					checkJSON(t, body["rows"], tc.rows)
				})
			}
			// MySQL binds a shared name to the first computed item, so these
			// returned rows that ignored the requested NULL placement. PostgreSQL
			// reports the same names as ambiguous. Both are refused before SQL runs.
			for _, tc := range []struct{ columns, order string }{
				{"COUNT(*) AS n, reading AS n", "GROUP BY reading ORDER BY n ASC NULLS LAST LIMIT 3"},
				{"reading AS n, COUNT(*) AS n", "GROUP BY reading ORDER BY n ASC NULLS LAST LIMIT 3"},
				{"reading AS n, id AS n", "ORDER BY n DESC NULLS FIRST LIMIT 3"},
				{"reading, id AS reading", "ORDER BY reading DESC NULLS FIRST LIMIT 3"},
				{"id AS reading, reading", "ORDER BY reading DESC NULLS FIRST LIMIT 3"},
			} {
				query := "SELECT " + tc.columns + " FROM null_order_rows " + tc.order
				client.call(t, scoped.Name, "run_sql", document{"target": scoped.Name, "database": scoped.Database, "sql": query}, false)
			}
			// PostgreSQL gives the unaliased aggregate the same name as the
			// projected column. On MySQL, only the projected column is named count.
			for _, tc := range []struct{ columns, mysqlRows string }{
				{"COUNT(*), reading AS count", "[[3,0],[3,1],[2,2]]"},
				{"reading AS count, COUNT(*)", "[[0,3],[1,3],[2,2]]"},
			} {
				t.Run(tc.columns, func(t *testing.T) {
					query := "SELECT " + tc.columns + " FROM null_order_rows GROUP BY reading ORDER BY count ASC NULLS LAST LIMIT 3"
					mysql := scoped.Engine == "mysql"
					body := client.call(t, scoped.Name, "run_sql", document{"target": scoped.Name, "database": scoped.Database, "sql": query}, mysql)
					if mysql {
						checkJSON(t, body["rows"], tc.mysqlRows)
					}
				})
			}
			checkBoundaryAudit(t, client, "null_order_rows")
		})
	}
}
