//go:build integration && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Rebuild the same bounded wire command as the reader so the owner can
// explain the actual view pipeline and observe any native memory refusal.
func (f *impactFixture) mongoQuery(t *testing.T, q impactQuery) bson.D {
	t.Helper()
	raw, err := json.Marshal(q.args)
	if err != nil {
		t.Fatal(err)
	}
	var a arguments
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	p, err := mongoPipeline(q.tool, f.target.Objects["impact_rows"], a)
	if err != nil {
		t.Fatal(err)
	}
	limit := RowLimit
	if a.Limit != nil {
		limit = *a.Limit
	}
	p = append(p, stage("$limit", limit+1))
	return bson.D{{Key: "aggregate", Value: "impact_rows"}, {Key: "pipeline", Value: p}, {Key: "cursor", Value: stage("batchSize", limit+1)}, {Key: "allowDiskUse", Value: false}}
}

func (f *impactFixture) explainMongo(t *testing.T, q impactQuery) {
	t.Helper()
	var raw bson.Raw
	err := f.mongo.RunCommand(t.Context(), bson.D{{Key: "explain", Value: f.mongoQuery(t, q)}, {Key: "verbosity", Value: "executionStats"}}).Decode(&raw)
	if err != nil {
		t.Fatal(err)
	}
	planner := raw
	var extra []string
	if stages, ok := raw.Lookup("stages").ArrayOK(); ok {
		entries, err := stages.Values()
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			doc := entry.Document()
			els, err := doc.Elements()
			if err != nil || len(els) == 0 {
				t.Fatal("empty explain stage", err)
			}
			extra = append(extra, els[0].Key())
			if cursor, ok := doc.Lookup("$cursor").DocumentOK(); ok {
				planner = cursor
			}
		}
	}
	var parsed struct {
		QueryPlanner bson.D `bson:"queryPlanner"`
		Execution    *struct {
			Docs int `bson:"totalDocsExamined"`
			Keys int `bson:"totalKeysExamined"`
		} `bson:"executionStats"`
	}
	if err := bson.Unmarshal(planner, &parsed); err != nil || parsed.Execution == nil {
		t.Fatal("missing execution plan", err)
	}
	impactLog(t, "mongodb", "plan_"+q.name, document{"operators": planNodes(parsed.QueryPlanner, "mongodb"), "pipeline_stages": extra, "documents_examined": parsed.Execution.Docs, "keys_examined": parsed.Execution.Keys})
}

func (f *impactFixture) mongoEvidence(t *testing.T) {
	t.Helper()
	queries := f.queries()
	for _, q := range queries {
		f.explainMongo(t, q)
	}
	for _, paired := range []bool{false, true} {
		ctx, cancel := impactContext(t)
		startWait, err := f.mongoWaits(ctx)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		var read <-chan impactReply
		if paired {
			read = f.startRead(ctx, queries[2])
		}
		start := time.Now()
		// Ordinary, idempotent collection metadata migration on the private table.
		err = f.mongo.RunCommand(ctx, bson.D{{Key: "collMod", Value: "impact_events"}, {Key: "validator", Value: bson.D{}}}).Err()
		end := time.Now()
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		overlapped := false
		if paired {
			reply := <-read
			result := f.client.checkResult(t, f.target.Name, queries[2].tool, "ok", reply.result, reply.err)
			checkJSON(t, result["rows"], queries[2].want)
			overlapped = start.Before(reply.end) && reply.start.Before(end)
		}
		last, err := f.mongoWaits(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		impactLog(t, "mongodb", "migration", document{"with_reader": paired, "client_intervals_overlapped": overlapped, "elapsed_us": end.Sub(start).Microseconds(), "collection_wait_count": last.Count - startWait.Count, "collection_wait_us": last.Micros - startWait.Micros})
	}
	f.mongoMemory(t, queries)
	for _, q := range queries {
		if q.name == "sort" || q.name == "group" || q.name == "distinct" {
			f.checkedRead(t, q)
		}
	}
}

func (f *impactFixture) mongoMemory(t *testing.T, queries []impactQuery) {
	t.Helper()
	// Only this separate probe changes the disposable server. The client,
	// query and data stay identical to the ordinary grouping/sort/distinct.
	admin := f.mongo.Client().Database("admin")
	names := []string{"internalDocumentSourceGroupMaxMemoryBytes", "internalQuerySlotBasedExecutionHashAggApproxMemoryUseInBytesBeforeSpill", "internalQueryMaxBlockingSortMemoryUsageBytes"}
	get := stage("getParameter", 1)
	for _, name := range names {
		get = append(get, bson.E{Key: name, Value: 1})
	}
	var original bson.M
	if err := admin.RunCommand(t.Context(), get).Decode(&original); err != nil {
		t.Fatal(err)
	}
	// Defers below restore individual parameters before this final readback.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var restored bson.M
		if err := admin.RunCommand(ctx, get).Decode(&restored); err != nil {
			t.Error(err)
			return
		}
		values := make(map[string]any)
		for _, name := range names {
			if restored[name] != original[name] {
				t.Errorf("fixture parameter %s did not return to its original setting", name)
			}
			values[name] = restored[name]
		}
		impactLog(t, "mongodb", "restored_memory_limits_bytes", values)
	}()
	for _, name := range names {
		old, ok := original[name]
		if !ok {
			t.Fatal("fixture lacks", name)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := admin.RunCommand(ctx, bson.D{{Key: "setParameter", Value: 1}, {Key: name, Value: old}}).Err(); err != nil {
				t.Error(err)
			}
		}()
		if err := admin.RunCommand(t.Context(), bson.D{{Key: "setParameter", Value: 1}, {Key: name, Value: 64}}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range queries {
		if q.name != "sort" && q.name != "group" && q.name != "distinct" {
			continue
		}
		ctx, cancel := impactContext(t)
		cur, err := f.mongo.RunCommandCursor(ctx, f.mongoQuery(t, q))
		if err == nil {
			for cur.Next(ctx) {
			}
			err = cur.Err()
			_ = cur.Close(ctx)
		}
		cancel()
		outcome := "ok"
		nativeCode := 0
		if err != nil {
			var ce mongo.CommandError
			if !errors.As(err, &ce) || ce.Code != 292 {
				t.Fatalf("unexpected native memory outcome: %v", err)
			}
			nativeCode = int(ce.Code)
			outcome = "unavailable"
		}
		got := f.client.callOutcome(t, f.target.Name, q.tool, q.args, outcome)
		if outcome == "ok" {
			checkJSON(t, got[q.field], q.want)
		} else if got["message"] != "The database operation could not complete." || got["rows"] != nil {
			t.Fatal("unsanitized memory error or partial rows")
		}
		impactLog(t, "mongodb", "memory_"+q.name, document{"fixture_limit_bytes": 64, "native_code": nativeCode, "public_outcome": outcome})
	}
}
