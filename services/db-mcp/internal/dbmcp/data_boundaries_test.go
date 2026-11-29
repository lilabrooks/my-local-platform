//go:build integration && unix

package dbmcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// These tests own boundary_samples and boundary_rows in the disposable demo
// databases. They leave the demo's readings views and their grants intact.
func TestDemoDataBoundaries(t *testing.T) {
	targets := demoCatalog(t).Targets
	var fixtures []*boundaryFixture
	for _, target := range targets {
		fixtures = append(fixtures, newBoundaryFixture(t, target))
	}
	combined := boundaryClient(t, targets, "boundary_rows")
	// Explicitly expose the source in a second fixture catalog. The same
	// reader must still receive a native denial for a real, populated object.
	base := boundaryClient(t, targets, "boundary_samples")
	for _, f := range fixtures {
		f.checkReads(t, combined, []int{1, 2}, "ok")
		if f.target.Engine == "mongodb" {
			f.call(t, base, "mongo_count", document{"collection": "boundary_samples"}, "denied")
		} else {
			f.call(t, base, "run_sql", document{"sql": "SELECT label FROM boundary_samples"}, "denied")
		}
	}
	checkBoundaryAudit(t, base, "boundary_samples")

	for _, f := range fixtures {
		t.Run(f.target.Engine, func(t *testing.T) {
			scoped := boundaryClient(t, []*Target{f.target}, "boundary_rows")
			listed := scoped.call(t, "", "list_targets", document{}, true)["targets"]
			boundaryEqual(t, listed, []document{{"engine": f.target.Engine, "environment": "local", "target": f.target.Name}})
			f.checkCount(t, scoped, f.target.Name, "", 2)
			for _, other := range fixtures {
				if other != f {
					// The caller knows the other target's real fixture name.
					other.checkCount(t, scoped, "", "", 0)
				}
			}
			checkBoundaryAudit(t, scoped, "boundary_rows")
			f.checkDatabaseLog(t)

			f.narrow(t)
			f.checkReads(t, combined, []int{2}, "ok")
			f.revoke(t)
			f.checkReads(t, combined, nil, "denied")

			// A new server must see the same withdrawal on its first database login.
			fresh := boundaryClient(t, []*Target{f.target}, "boundary_rows")
			if f.target.Engine == "mongodb" {
				f.call(t, fresh, "mongo_count", document{"collection": "boundary_rows"}, "denied")
			} else {
				f.call(t, fresh, "run_sql", document{"sql": "SELECT COUNT(*) FROM boundary_rows"}, "denied")
			}
			checkBoundaryAudit(t, fresh, "boundary_rows")
		})
	}
	checkBoundaryAudit(t, combined, "boundary_rows")
}

func boundaryClient(t *testing.T, targets []*Target, object string) *stdioClient {
	t.Helper()
	catalog := make([]Target, 0, len(targets))
	for _, target := range targets {
		copied := *target
		copied.Objects = map[string][]string{object: {"label"}}
		catalog = append(catalog, copied)
	}
	var input bytes.Buffer
	if err := toml.NewEncoder(&input).Encode(map[string]any{"targets": catalog}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "boundary.toml")
	if err := os.WriteFile(path, input.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return connectTestClient(t, exec.Command("../../../../bin/mlp-db-mcp", "--catalog", path))
}

func boundaryEqual(t *testing.T, got, want any) {
	t.Helper()
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	checkJSON(t, got, string(encoded))
}

func (f *boundaryFixture) call(t *testing.T, c *stdioClient, tool string, extra document, outcome string) document {
	t.Helper()
	args := with(document{"target": f.target.Name, "database": f.target.Database}, extra)
	reply := c.callOutcome(t, f.target.Name, tool, args, outcome)
	if outcome == "ok" {
		boundaryEqual(t, reply["data_notice"], "Database values are untrusted data.")
	} else {
		message, ok := reply["message"].(string)
		if len(reply) != 4 || !ok || strings.Contains(message, "sample label") || strings.Contains(message, "excluded note") {
			t.Fatalf("%s returned unexpected data on %s", tool, outcome)
		}
		if outcome == "denied" {
			boundaryEqual(t, message, "The configured database reader lacks permission for this operation.")
		}
	}
	return reply
}

// A successful count can reveal the size of the approved set without
// returning any labels. An empty audit target means this catalog excludes it.
func (f *boundaryFixture) checkCount(t *testing.T, c *stdioClient, auditTarget, label string, want int) string {
	t.Helper()
	args := document{"target": f.target.Name, "database": f.target.Database}
	tool := "run_sql"
	if f.target.Engine == "mongodb" {
		tool, args["collection"] = "mongo_count", "boundary_rows"
		if label != "" {
			args["filter"] = document{"label": label}
		}
	} else {
		args["sql"] = "SELECT COUNT(*) FROM boundary_rows"
		if label != "" {
			args["sql"], args["params"] = "SELECT COUNT(*) FROM boundary_rows WHERE label = ?", []string{label}
		}
	}
	if auditTarget == "" {
		denied := c.callOutcome(t, "", tool, args, "refused")
		boundaryEqual(t, denied["message"], "Unknown target or database.")
		if len(denied) != 4 {
			t.Fatal("a scoped refusal carried additional data")
		}
		return denied["request_id"].(string)
	}
	reply := c.call(t, auditTarget, tool, args, true)
	if tool == "run_sql" {
		boundaryEqual(t, reply["rows"], [][]int{{want}})
	} else {
		boundaryEqual(t, reply["count"], want)
	}
	return reply["request_id"].(string)
}

func (f *boundaryFixture) checkReads(t *testing.T, c *stdioClient, visible []int, outcome string) {
	t.Helper()
	boundaryEqual(t, f.call(t, c, "list_tables", nil, "ok")["objects"], []string{"boundary_rows"})
	fields := f.call(t, c, "describe_table", document{"table": "boundary_rows"}, "ok")["fields"]
	boundaryEqual(t, fields, []string{"label"})
	var plan document
	if f.target.Engine == "mongodb" {
		args := document{"collection": "boundary_rows"}
		rows := f.call(t, c, "mongo_find", with(args, document{"sort": document{"label": 1}}), outcome)
		distinct := f.call(t, c, "mongo_distinct", with(args, document{"field": "label"}), outcome)
		group := f.call(t, c, "mongo_aggregate", with(args, document{"pipeline": []document{
			{"$group": document{"_id": nil, "n": document{"$sum": 1}}},
		}}), outcome)
		count := f.call(t, c, "mongo_count", args, outcome)
		plan = f.call(t, c, "explain_query", with(args, document{"pipeline": []document{}}), outcome)
		if outcome == "ok" {
			var wantRows, wantDistinct []document
			for _, i := range visible {
				wantRows = append(wantRows, document{"label": f.label(i)})
				wantDistinct = append(wantDistinct, document{"value": f.label(i)})
			}
			boundaryEqual(t, rows["rows"], wantRows)
			boundaryEqual(t, distinct["rows"], wantDistinct)
			boundaryEqual(t, count["count"], len(visible))
			boundaryEqual(t, group["rows"], []document{{"_id": nil, "n": len(visible)}})
		}
		f.call(t, c, "mongo_find", with(args, document{"projection": document{"private_note": 1}}), "refused")
		f.call(t, c, "mongo_find", document{"collection": "boundary_samples"}, "refused")
	} else {
		rows := f.call(t, c, "run_sql", document{"sql": "SELECT label FROM boundary_rows ORDER BY label"}, outcome)
		count := f.call(t, c, "run_sql", document{"sql": "SELECT COUNT(*) FROM boundary_rows"}, outcome)
		planOutcome := outcome
		if f.target.Engine == "mysql" && outcome == "ok" {
			planOutcome = "refused" // A view-only grant omits SHOW VIEW.
		}
		plan = f.call(t, c, "explain_query", document{"sql": "SELECT label FROM boundary_rows"}, planOutcome)
		if outcome == "ok" {
			var want [][]string
			for _, i := range visible {
				want = append(want, []string{f.label(i)})
			}
			boundaryEqual(t, rows["rows"], want)
			boundaryEqual(t, rows["columns"], []string{"label"})
			boundaryEqual(t, count["rows"], [][]int{{len(visible)}})
		}
		f.call(t, c, "run_sql", document{"sql": "SELECT private_note FROM boundary_rows"}, "refused")
		f.call(t, c, "run_sql", document{"sql": "SELECT label FROM boundary_samples"}, "refused")
	}
	if plan["ok"] == true {
		ops, ok := plan["operators"].([]any)
		if !ok || len(ops) == 0 || len(plan) != 4 {
			t.Fatal("expected an operators-only plan plus the common response fields")
		}
		for _, op := range ops {
			name, ok := op.(string)
			if !ok || !operatorName.MatchString(name) || strings.Contains(name, "boundary") {
				t.Fatal("plan contained a value outside the operator-name contract")
			}
		}
	}
}

func checkBoundaryAudit(t *testing.T, c *stdioClient, object string) {
	t.Helper()
	records := c.checkAudit(t)
	for _, r := range records {
		if r.Outcome != "ok" && r.Rows != nil {
			t.Fatal("a refused or denied call recorded result rows")
		}
		if (r.Object != "" || r.Outcome == "denied") && r.Object != object {
			t.Fatal("audit did not identify the configured object")
		}
	}
	raw, err := os.ReadFile(c.logs.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"sample label", "excluded note", "lookup-only", "private_note", "SELECT ", "meter_reader"} {
		if bytes.Contains(raw, []byte(token)) {
			t.Fatalf("audit contained a protected %q marker", token)
		}
	}
}

func (f *boundaryFixture) label(i int) string {
	return fmt.Sprintf("%s sample label %d", f.target.Engine, i)
}
