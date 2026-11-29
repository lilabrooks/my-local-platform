//go:build integration && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const resourceView = "resource_samples"
const resourceFieldBytes = 48 * 1024

// The extra view and its reader grant belong to this test. The regular demo
// catalog and the three ordinary readings views retain their seed and grants.
func resourceCatalog(t *testing.T, root string) (*Catalog, string) {
	t.Helper()
	cat := demoCatalog(t)
	for _, target := range cat.Targets {
		owner := newBaselineObserver(t, t.Context(), target)
		if target.Engine == "mongodb" {
			db := owner.mongo.Database(target.Database)
			view := db.Collection(resourceView)
			pipeline := mongo.Pipeline{
				stage("$match", stage("sequence_no", stage("$lte", 2))),
				stage("$project", bson.D{{Key: "_id", Value: 0}, {Key: "sequence_no", Value: 1}, {Key: "sample", Value: stage("$cond", bson.A{stage("$eq", bson.A{"$sequence_no", 1}), strings.Repeat("x", resourceFieldBytes), "short"})}}),
			}
			if err := db.CreateView(t.Context(), resourceView, "readings", pipeline); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := view.Drop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			privileges := bson.A{bson.D{{Key: "resource", Value: bson.D{{Key: "db", Value: target.Database}, {Key: "collection", Value: resourceView}}}, {Key: "actions", Value: bson.A{"find"}}}}
			change := func(action string) error {
				return db.RunCommand(context.Background(), bson.D{{Key: action, Value: "read_meter_view"}, {Key: "privileges", Value: privileges}}).Err()
			}
			if err := change("grantPrivilegesToRole"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := change("revokePrivilegesFromRole"); err != nil {
					t.Error(err)
				}
			})
		} else {
			query := "CREATE VIEW " + resourceView + " AS SELECT sequence_no, CASE WHEN sequence_no=1 THEN REPEAT('x',49152) ELSE 'short' END AS sample FROM readings WHERE sequence_no<=2"
			if _, err := owner.db.ExecContext(t.Context(), query); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := owner.db.ExecContext(context.Background(), "DROP VIEW "+resourceView); err != nil {
					t.Error(err)
				}
			})
			grantee := "meter_reader"
			if target.Engine == "mysql" {
				grantee = "'meter_reader'@'%'"
			}
			if _, err := owner.db.ExecContext(t.Context(), "GRANT SELECT ON "+resourceView+" TO "+grantee); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := owner.db.ExecContext(context.Background(), "REVOKE SELECT ON "+resourceView+" FROM "+grantee); err != nil {
					t.Error(err)
				}
			})
		}
	}
	src, err := os.ReadFile(filepath.Join(root, "services", "db-mcp", "demo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	srcText := strings.ReplaceAll(string(src), "../../local/tmp/db-mcp/", filepath.ToSlash(filepath.Join(root, "local", "tmp", "db-mcp"))+"/")
	srcText = strings.ReplaceAll(srcText, "[targets.objects]", "[targets.objects]\n"+resourceView+` = ["sequence_no","sample"]`)
	path := filepath.Join(t.TempDir(), "catalog.toml")
	if err := os.WriteFile(path, []byte(srcText), 0600); err != nil {
		t.Fatal(err)
	}
	scoped, err := LoadCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	return scoped, path
}

func TestDemoResourceRows(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cat, path := resourceCatalog(t, root)
	for _, target := range cat.Targets {
		t.Run(target.Engine, func(t *testing.T) {
			cmd := exec.Command(filepath.Join(root, "bin", "mlp-db-mcp"), "--catalog", path)
			client := connectTestClient(t, cmd)
			tool := "run_sql"
			wide := document{"target": target.Name, "database": target.Database, "sql": "SELECT sample FROM " + resourceView + " ORDER BY sequence_no"}
			small := with(wide, document{"sql": "SELECT sequence_no FROM " + resourceView + " ORDER BY sequence_no"})
			empty := with(wide, document{"sql": "SELECT sample FROM " + resourceView + " WHERE sequence_no=999"})
			want := "[[1],[2]]"
			if target.Engine == "mongodb" {
				tool = "mongo_find"
				wide = document{"target": target.Name, "database": target.Database, "collection": resourceView, "projection": document{"sample": 1}, "sort": document{"sequence_no": 1}}
				small = with(wide, document{"projection": document{"sequence_no": 1}})
				empty = with(wide, document{"filter": document{"sequence_no": 999}})
				want = `[{"sequence_no":1},{"sequence_no":2}]`
			}
			start := make(chan struct{})
			type call struct {
				index int
				res   *mcp.CallToolResult
				err   error
			}
			results := make(chan call, 2)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			for index, args := range []document{wide, small} {
				go func() {
					<-start
					r, err := client.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
					results <- call{index, r, err}
				}()
			}
			close(start)
			for range 2 {
				r := <-results
				doc := client.checkResult(t, target.Name, tool, "ok", r.res, r.err)
				if r.index == 0 {
					checkJSON(t, doc["rows"], "[]")
					checkJSON(t, doc["truncated"], "true")
				} else {
					checkJSON(t, doc["rows"], want)
					checkJSON(t, doc["truncated"], "false")
				}
				t.Logf("offered together: case=%d tool_bytes=%d rows=%v truncated=%v", r.index, client.calls[doc["request_id"].(string)].Bytes, doc["row_count"], doc["truncated"])
			}
			noRows := client.call(t, target.Name, tool, empty, true)
			checkJSON(t, noRows["rows"], "[]")
			checkJSON(t, noRows["truncated"], "false")
			checkJSON(t, client.call(t, target.Name, tool, small, true)["rows"], want)
			client.checkAudit(t)
			if os.Getenv("MLP_RESOURCE_RSS") == "1" {
				rss := cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
				if runtime.GOOS != "darwin" {
					rss *= 1024
				}
				t.Logf("native stdio child peak RSS %d bytes", rss)
				if rss <= 0 || rss > 192<<20 {
					t.Fatalf("child exceeded 192 MiB fixture budget: %d", rss)
				}
				measureResultStages(t, target, wide, tool)
			}
		})
	}
}

// TotalAlloc is the test process's cumulative allocator counter. Keep the
// native-read and response-encoding intervals separate from child peak RSS.
func measureResultStages(t *testing.T, target *Target, wide document, tool string) {
	t.Helper()
	raw, err := json.Marshal(wide)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := LoadTools()
	if err != nil {
		t.Fatal(err)
	}
	defer tools.Close()
	args, err := decodeArguments(raw, tools.definitions[tool].shape)
	if err != nil {
		t.Fatal(err)
	}
	app := application{catalog: &Catalog{byName: map[string]*Target{target.Name: target}}, pools: tools.pools}
	id := fixtureRequestID("fixture-measure")
	var before, decoded, encoded runtime.MemStats
	runtime.ReadMemStats(&before)
	doc, err := app.dispatch(t.Context(), tool, args, RowLimit, &auditRecord{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&decoded)
	doc["ok"], doc["request_id"], doc["data_notice"] = true, id, "Database values are untrusted data."
	body, _, err := fit(doc, RowLimit)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&encoded)
	t.Logf("field_bytes=%d dispatch_allocated_bytes=%d fit_allocated_bytes=%d compact_tool_bytes=%d", resourceFieldBytes, decoded.TotalAlloc-before.TotalAlloc, encoded.TotalAlloc-decoded.TotalAlloc, len(body))
}

func TestDemoResourceNativeScalars(t *testing.T) {
	cat := demoCatalog(t)
	pg := cat.byName["demo-postgres"]
	pgQuery := `SELECT NULL::float8, 'NaN'::float8, '[non-scalar]'::text, decode('ff','hex'), 9007199254740993::int8, DATE '0001-01-01' FROM readings LIMIT 1`
	doc, err := fixturePools(t).readSQL(t.Context(), pg, &auditRecord{ID: fixtureRequestID("resource-scalars")}, statement{text: pgQuery}, false)
	if err != nil {
		t.Fatal(err)
	}
	checkJSON(t, doc["rows"], `[[null,{"unavailable_value":"non_finite"},"[non-scalar]",{"unavailable_value":"non_scalar"},9007199254740993,"0001-01-01"]]`)
	my := cat.byName["demo-mysql"]
	db, err := openSQL(my, "resource-sql-mode")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var mode string
	if err := db.QueryRowContext(t.Context(), "SELECT @@SESSION.sql_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(strings.Split(mode, ","), "NO_ZERO_DATE") {
		t.Log("fixture session has NO_ZERO_DATE; omitted native zero date")
	} else {
		doc, err := fixturePools(t).readSQL(t.Context(), my, &auditRecord{ID: fixtureRequestID("resource-zero-date")}, statement{text: `SELECT CAST('0000-00-00' AS DATE) FROM readings LIMIT 1`}, false)
		if err != nil {
			t.Fatal(err)
		}
		checkJSON(t, doc["rows"], `[[{"unavailable_value":"ambiguous_date"}]]`)
	}
}
