//go:build integration && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type impactFixture struct {
	boundaryFixture
	app    *baselineObserver
	client *stdioClient
}

// The private tick is the application's write/readback. The reader's views
// expose three immutable fields. The original meter seed and grants stay intact.
func newImpactFixture(t *testing.T, target *Target, root string) *impactFixture {
	t.Helper()
	owner := newBaselineObserver(t, t.Context(), target)
	f := &impactFixture{boundaryFixture: boundaryFixture{target: target, sql: owner.db}}
	fields := []string{"id", "watts", "bucket"}
	copyTarget := *target
	copyTarget.Objects = map[string][]string{"impact_rows": fields}
	if target.Engine == "mongodb" {
		f.mongo = owner.mongo.Database(target.Database)
		f.mongoCommand(t, stage("create", "impact_events"))
		t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "impact_events")) })
		var seed []bson.D
		for id := 1; id <= 64; id++ {
			var bucket any = id % 4
			if id%8 == 0 {
				bucket = nil
			}
			seed = append(seed, bson.D{{Key: "id", Value: id}, {Key: "watts", Value: id * 10}, {Key: "bucket", Value: bucket}, {Key: "tick", Value: 0}})
		}
		col := f.mongo.Collection("impact_events")
		if _, err := col.InsertMany(t.Context(), seed); err != nil {
			t.Fatal(err)
		}
		if _, err := col.Indexes().CreateOne(t.Context(), mongo.IndexModel{Keys: stage("id", 1)}); err != nil {
			t.Fatal(err)
		}
		projection := bson.D{{Key: "_id", Value: 0}, {Key: "id", Value: 1}, {Key: "watts", Value: 1}, {Key: "bucket", Value: 1}}
		if err := f.mongo.CreateView(t.Context(), "impact_rows", "impact_events", mongo.Pipeline{stage("$project", projection)}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "impact_rows")) })
		priv := bson.A{bson.M{"resource": bson.M{"db": target.Database, "collection": "impact_rows"}, "actions": bson.A{"find"}}}
		f.mongoCommand(t, bson.D{{Key: "grantPrivilegesToRole", Value: "read_meter_view"}, {Key: "privileges", Value: priv}})
		t.Cleanup(func() {
			f.cleanupMongo(t, bson.D{{Key: "revokePrivilegesFromRole", Value: "read_meter_view"}, {Key: "privileges", Value: priv}})
		})
	} else {
		ddl := "CREATE TABLE impact_events (id INT PRIMARY KEY, watts INT, bucket INT, tick INT NOT NULL)"
		if target.Engine == "postgres" {
			ddl += " PARTITION BY RANGE (id)"
		}
		f.exec(t, ddl)
		t.Cleanup(func() { f.cleanupSQL(t, "DROP TABLE impact_events") })
		if target.Engine == "postgres" {
			f.exec(t, "CREATE TABLE impact_low PARTITION OF impact_events FOR VALUES FROM (1) TO (33)")
			f.exec(t, "CREATE TABLE impact_high PARTITION OF impact_events FOR VALUES FROM (33) TO (65)")
		}
		f.exec(t, "INSERT INTO impact_events SELECT sequence_no,watts,CASE WHEN MOD(sequence_no,8)=0 THEN NULL ELSE MOD(sequence_no,4) END,0 FROM meter_events")
		f.sqlView(t, "impact_rows", "CREATE VIEW impact_rows AS SELECT id,watts,bucket FROM impact_events")
		// This one-row delay gives the independent observer time to see an
		// actual MCP reader and an actual DDL waiter. It is outside all cohorts.
		delayView := "CREATE VIEW impact_gate AS SELECT id FROM impact_events, (SELECT pg_sleep(0.75)) AS pause WHERE id=17"
		if target.Engine == "mysql" {
			delayView = "CREATE VIEW impact_gate AS SELECT id FROM impact_events WHERE id=17 AND SLEEP(0.75)=0"
			f.sqlView(t, "impact_mat", "CREATE ALGORITHM=TEMPTABLE VIEW impact_mat AS SELECT id,watts,bucket FROM impact_events")
			copyTarget.Objects["impact_mat"] = fields
		} else {
			f.exec(t, "ANALYZE impact_events")
		}
		f.sqlView(t, "impact_gate", delayView)
		copyTarget.Objects["impact_gate"] = []string{"id"}
	}
	f.target = &copyTarget
	f.app = newBaselineObserver(t, t.Context(), target)
	path := writeFixtureCatalog(t, []*Target{&copyTarget})
	f.client = connectTestClient(t, exec.Command(filepath.Join(root, "bin", "mlp-db-mcp"), "--catalog", path))
	return f
}

func (f *impactFixture) sqlView(t *testing.T, name, ddl string) {
	t.Helper()
	f.exec(t, ddl)
	t.Cleanup(func() { f.cleanupSQL(t, "DROP VIEW "+name) })
	role := "meter_reader"
	if f.target.Engine == "mysql" {
		role = "'meter_reader'@'%'"
	}
	f.exec(t, "GRANT SELECT ON "+name+" TO "+role)
	t.Cleanup(func() { f.cleanupSQL(t, "REVOKE SELECT ON "+name+" FROM "+role) })
}

type impactQuery struct {
	name, tool  string
	args        document
	field, want string
}

func (f *impactFixture) queries() []impactQuery {
	base := document{"target": f.target.Name, "database": f.target.Database}
	if f.target.Engine == "mongodb" {
		base["collection"] = "impact_rows"
		return []impactQuery{
			{"point", "mongo_find", with(base, document{"filter": document{"id": 17}, "projection": document{"id": 1}}), "rows", `[{"id":17}]`},
			{"sort", "mongo_find", with(base, document{"sort": document{"bucket": 1, "id": 1}, "projection": document{"id": 1}, "limit": 2}), "rows", `[{"id":8},{"id":16}]`},
			{"group", "mongo_aggregate", with(base, document{"pipeline": json.RawMessage(`[{"$group":{"_id":"$bucket","n":{"$sum":1}}},{"$sort":{"_id":1}}]`)}), "rows", `[{"_id":null,"n":8},{"_id":0,"n":8},{"_id":1,"n":16},{"_id":2,"n":16},{"_id":3,"n":16}]`},
			{"numeric", "mongo_count", with(base, document{"filter": document{"watts": document{"$gt": 10.5}}}), "count", "63"},
			{"distinct", "mongo_distinct", with(base, document{"field": "bucket"}), "rows", `[{"value":null},{"value":0},{"value":1},{"value":2},{"value":3}]`},
		}
	}
	row := func(name, query, want string, params ...any) impactQuery {
		args := with(base, document{"sql": query})
		if len(params) > 0 {
			args["params"] = params
		}
		return impactQuery{name, "run_sql", args, "rows", want}
	}
	q := []impactQuery{
		row("point", "SELECT id FROM impact_rows WHERE id=?", "[[17]]", json.Number("17")),
		row("sort", "SELECT id FROM impact_rows ORDER BY bucket ASC NULLS FIRST, id LIMIT 2", "[[8],[16]]"),
		row("group", "SELECT bucket,COUNT(*) AS n FROM impact_rows GROUP BY bucket ORDER BY bucket ASC NULLS FIRST", "[[null,8],[0,8],[1,16],[2,16],[3,16]]"),
		row("numeric", "SELECT COUNT(*) FROM impact_rows WHERE watts>?", "[[63]]", json.Number("10.5")),
	}
	if f.target.Engine == "mysql" {
		return append(q, row("materialized", "SELECT id FROM impact_mat WHERE id=?", "[[17]]", json.Number("17")))
	}
	return append(q, row("range", "SELECT id FROM impact_rows WHERE id>=? ORDER BY id LIMIT 2", "[[33],[34]]", json.Number("33")))
}

func (f *impactFixture) checkedRead(t *testing.T, q impactQuery) {
	t.Helper()
	body := f.client.call(t, f.target.Name, q.tool, q.args, true)
	checkJSON(t, body[q.field], q.want)
}

func (f *impactFixture) writeTick(ctx context.Context, reset bool) error {
	if f.mongo != nil {
		update := bson.M{"$inc": bson.M{"tick": 1}}
		if reset {
			update = bson.M{"$set": bson.M{"tick": 0}}
		}
		r, err := f.app.mongo.Database(f.target.Database).Collection("impact_events").UpdateOne(ctx, stage("id", 17), update)
		if err == nil && r.MatchedCount != 1 {
			return errImpactRow
		}
		return err
	}
	value := "tick+1"
	if reset {
		value = "0"
	}
	_, err := f.app.db.ExecContext(ctx, "UPDATE impact_events SET tick="+value+" WHERE id=17")
	return err
}

func (f *impactFixture) readTick(ctx context.Context) (int, error) {
	var tick int
	if f.mongo != nil {
		var d struct{ Tick int }
		err := f.app.mongo.Database(f.target.Database).Collection("impact_events").FindOne(ctx, stage("id", 17)).Decode(&d)
		return d.Tick, err
	}
	err := f.app.db.QueryRowContext(ctx, "SELECT tick FROM impact_events WHERE id=17").Scan(&tick)
	return tick, err
}

func impactContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(t.Context(), 5*time.Second)
}
