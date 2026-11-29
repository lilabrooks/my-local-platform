//go:build integration && unix

package dbmcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const scaleRows = 131072

type scaleFixture struct {
	boundaryFixture
	app       *baselineObserver
	container string
}

func (f *scaleFixture) seed(t *testing.T) {
	t.Helper()
	if f.mongo != nil {
		f.mongoCommand(t, stage("create", "scale_events"))
		t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "scale_events")) })
		col := f.mongo.Collection("scale_events")
		for offset := 0; offset < scaleRows; offset += 1024 {
			docs := make([]bson.D, 0, 1024)
			for n := 1; n <= 1024; n++ {
				id := offset + n
				digest := sha256.Sum256([]byte(fmt.Sprint(id)))
				docs = append(docs, bson.D{{Key: "_id", Value: id}, {Key: "id", Value: id}, {Key: "bucket", Value: id % 16}, {Key: "tick", Value: 0}, {Key: "pad", Value: strings.Repeat(fmt.Sprintf("%x", digest), 3)}})
			}
			if _, err := col.InsertMany(t.Context(), docs); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := col.Indexes().CreateOne(t.Context(), mongo.IndexModel{Keys: stage("id", 1)}); err != nil {
			t.Fatal(err)
		}
		if err := f.mongo.CreateView(t.Context(), "scale_readings", "scale_events", mongo.Pipeline{
			stage("$project", bson.D{{Key: "_id", Value: 0}, {Key: "id", Value: 1}, {Key: "bucket", Value: 1}}),
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "scale_readings")) })
		priv := bson.A{bson.M{"resource": bson.M{"db": f.target.Database, "collection": "scale_readings"}, "actions": bson.A{"find"}}}
		f.mongoCommand(t, bson.D{{Key: "grantPrivilegesToRole", Value: "read_meter_view"}, {Key: "privileges", Value: priv}})
		t.Cleanup(func() {
			f.cleanupMongo(t, bson.D{{Key: "revokePrivilegesFromRole", Value: "read_meter_view"}, {Key: "privileges", Value: priv}})
		})
		// Persist the loaded collection once so collStats can report allocated storage.
		if err := f.mongo.Client().Database("admin").RunCommand(t.Context(), stage("fsync", 1)).Err(); err != nil {
			t.Fatal(err)
		}
		return
	}
	f.exec(t, "CREATE TABLE scale_events (id INT PRIMARY KEY, bucket INT NOT NULL, tick INT NOT NULL, pad VARCHAR(192) NOT NULL)")
	t.Cleanup(func() { f.cleanupSQL(t, "DROP TABLE scale_events") })
	role := "'meter_reader'@'%'"
	if f.target.Engine == "postgres" {
		role = "meter_reader"
		f.exec(t, fmt.Sprintf("INSERT INTO scale_events SELECT id, id%%16, 0, repeat(encode(sha256(convert_to(id::text,'UTF8')),'hex'),3) FROM generate_series(1,%d) AS id", scaleRows))
		f.exec(t, "ANALYZE scale_events")
	} else {
		f.exec(t, fmt.Sprintf(`INSERT INTO scale_events (id,bucket,tick,pad)
			WITH RECURSIVE digits(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM digits WHERE i<511),
			ids AS (SELECT hi.i*512+lo.i+1 AS id FROM digits hi CROSS JOIN digits lo WHERE hi.i<%d)
			SELECT id, MOD(id,16), 0, REPEAT(SHA2(CAST(id AS CHAR),256),3) FROM ids`, scaleRows/512))
		f.exec(t, "ANALYZE TABLE scale_events")
	}
	f.exec(t, "CREATE VIEW scale_readings AS SELECT id,bucket FROM scale_events")
	t.Cleanup(func() { f.cleanupSQL(t, "DROP VIEW scale_readings") })
	f.exec(t, "GRANT SELECT ON scale_readings TO "+role)
	t.Cleanup(func() { f.cleanupSQL(t, "REVOKE SELECT ON scale_readings FROM "+role) })
}

// The owner writes a column excluded from the reader's view. A distinct value
// for each arrival detects an acknowledged update on the wrong key.
func (f *scaleFixture) writeTick(ctx context.Context, id, tick int) error {
	if f.mongo != nil {
		res, err := f.app.mongo.Database(f.target.Database).Collection("scale_events").UpdateOne(ctx, stage("id", id), stage("$set", stage("tick", tick)))
		if err != nil {
			return err
		}
		if res.MatchedCount != 1 {
			return fmt.Errorf("matched %d application documents", res.MatchedCount)
		}
		return nil
	}
	query := "UPDATE scale_events SET tick=? WHERE id=?"
	if f.target.Engine == "postgres" {
		query = "UPDATE scale_events SET tick=$1 WHERE id=$2"
	}
	_, err := f.app.db.ExecContext(ctx, query, tick, id)
	return err
}

func (f *scaleFixture) readTick(ctx context.Context, id int) (int, error) {
	if f.mongo != nil {
		var row struct{ Tick int }
		err := f.app.mongo.Database(f.target.Database).Collection("scale_events").FindOne(ctx, stage("id", id), options.FindOne().SetProjection(stage("tick", 1))).Decode(&row)
		return row.Tick, err
	}
	query := "SELECT tick FROM scale_events WHERE id=?"
	if f.target.Engine == "postgres" {
		query = "SELECT tick FROM scale_events WHERE id=$1"
	}
	var n int
	err := f.app.db.QueryRowContext(ctx, query, id).Scan(&n)
	return n, err
}

func (f *scaleFixture) diskFree(t *testing.T) int64 {
	t.Helper()
	path := map[string]string{"postgres": "/var/lib/postgresql", "mysql": "/var/lib/mysql", "mongodb": "/data/db"}[f.target.Engine]
	out, err := exec.CommandContext(t.Context(), "docker", "exec", f.container, "df", "-Pk", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || len(strings.Fields(lines[1])) < 4 {
		t.Fatalf("unexpected volume free-space result %q", out)
	}
	var freeKB int64
	if _, err := fmt.Sscan(strings.Fields(lines[1])[3], &freeKB); err != nil || freeKB < 2*1024*1024 {
		t.Fatalf("fixture requires 2 GiB free on its backing filesystem, saw %d KiB (%v)", freeKB, err)
	}
	return freeKB * 1024
}

func (f *scaleFixture) describe(t *testing.T) document {
	t.Helper()
	var version string
	var rows, data, index, cache int64
	ctx := t.Context()
	switch f.target.Engine {
	case "postgres":
		query := `SELECT version(), count(*), pg_table_size('scale_events'), pg_indexes_size('scale_events'), pg_size_bytes(current_setting('shared_buffers')) FROM scale_events`
		if err := f.sql.QueryRowContext(ctx, query).Scan(&version, &rows, &data, &index, &cache); err != nil {
			t.Fatal(err)
		}
	case "mysql":
		f.exec(t, "SET SESSION information_schema_stats_expiry=0")
		query := `SELECT version(), (SELECT count(*) FROM scale_events), data_length, index_length, @@innodb_buffer_pool_size FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='scale_events'`
		if err := f.sql.QueryRowContext(ctx, query).Scan(&version, &rows, &data, &index, &cache); err != nil {
			t.Fatal(err)
		}
	case "mongodb":
		var stats struct {
			Count, StorageSize, TotalIndexSize int64
		}
		if err := f.mongo.RunCommand(ctx, stage("collStats", "scale_events")).Decode(&stats); err != nil {
			t.Fatal(err)
		}
		rows, data, index = stats.Count, stats.StorageSize, stats.TotalIndexSize
		status := f.mongoStatus(t)
		version, cache = status.Version, status.WiredTiger.Cache.Maximum
	}
	if rows != scaleRows || data <= 0 || data+index > 128<<20 || cache <= 0 {
		t.Fatalf("seed bounds: rows=%d data=%d index=%d cache=%d", rows, data, index, cache)
	}
	return document{"version": version, "rows": rows, "table_or_collection_storage_bytes": data, "separate_index_bytes": index, "engine_cache_bytes": cache}
}

func (f *scaleFixture) active(ctx context.Context) (int, error) {
	if f.mongo != nil {
		cur, err := f.mongo.Client().Database("admin").Aggregate(ctx, mongo.Pipeline{
			stage("$currentOp", stage("allUsers", true)),
			stage("$match", bson.D{{Key: "active", Value: true}, {Key: "command.$db", Value: f.target.Database}, {Key: "command.aggregate", Value: "scale_readings"}}),
			stage("$count", "n"),
		})
		if err != nil {
			return 0, err
		}
		defer func() { _ = cur.Close(ctx) }()
		var docs []struct{ N int }
		if err := cur.All(ctx, &docs); err != nil || len(docs) == 0 {
			return 0, err
		}
		return docs[0].N, nil
	}
	query := "SELECT count(*) FROM pg_stat_activity WHERE usename=$1 AND state='active' AND query LIKE '%scale_readings%'"
	if f.target.Engine == "mysql" {
		query = "SELECT count(*) FROM information_schema.processlist WHERE user=? AND command='Query' AND info LIKE '%scale_readings%'"
	}
	var count int
	err := f.sql.QueryRowContext(ctx, query, f.target.Username).Scan(&count)
	return count, err
}

// Explain the same predicate through the compiler, outside all timed blocks.
func (f *scaleFixture) plan(t *testing.T, q scaleQuery) any {
	t.Helper()
	if f.mongo != nil {
		filter, err := json.Marshal(q.args["filter"])
		if err != nil {
			t.Fatal(err)
		}
		p, err := mongoPipeline(q.tool, f.target.Objects["scale_readings"], arguments{Filter: filter})
		if err != nil {
			t.Fatal(err)
		}
		cmd := bson.D{{Key: "aggregate", Value: "scale_readings"}, {Key: "pipeline", Value: append(p, stage("$limit", RowLimit+1))}, {Key: "cursor", Value: stage("batchSize", RowLimit+1)}, {Key: "allowDiskUse", Value: false}}
		var raw bson.Raw
		if err := f.mongo.RunCommand(t.Context(), bson.D{{Key: "explain", Value: cmd}, {Key: "verbosity", Value: "executionStats"}}).Decode(&raw); err != nil {
			t.Fatal(err)
		}
		// A view can report the query cursor inside stages or at the top level.
		stats := raw.Lookup("executionStats")
		if stages, ok := raw.Lookup("stages").ArrayOK(); ok {
			items, err := stages.Values()
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				if doc, ok := item.DocumentOK(); ok && doc.Lookup("$cursor").Type != 0 {
					stats = doc.Lookup("$cursor", "executionStats")
					break
				}
			}
		}
		doc, ok := stats.DocumentOK()
		if !ok {
			t.Fatal("missing MongoDB execution statistics")
		}
		return document{"documents_examined": doc.Lookup("totalDocsExamined").AsInt64(), "keys_examined": doc.Lookup("totalKeysExamined").AsInt64()}
	}
	stmt, err := compileSQL(f.target, q.args["sql"].(string), nil, RowLimit)
	if err != nil {
		t.Fatal(err)
	}
	prefix := "EXPLAIN ANALYZE "
	if f.target.Engine == "postgres" {
		prefix = "EXPLAIN (ANALYZE, BUFFERS) "
	}
	r, err := f.sql.QueryContext(t.Context(), prefix+stmt.text, stmt.args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var lines []string
	for r.Next() {
		var s string
		if err := r.Scan(&s); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, strings.Split(s, "\n")...)
	}
	if err := r.Err(); err != nil || len(lines) == 0 {
		t.Fatal("empty or incomplete native plan", err)
	}
	return document{"compiled": stmt.text, "plan": lines}
}
