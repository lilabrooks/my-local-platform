//go:build integration && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func checkMongoSemantics(t *testing.T, target *Target) {
	t.Helper()
	owner := newBaselineObserver(t, t.Context(), target)
	f := &boundaryFixture{target: target, mongo: owner.mongo.Database(target.Database)}
	f.mongoCommand(t, stage("create", "semantics_samples"))
	t.Cleanup(func() { f.cleanupMongo(t, stage("drop", "semantics_samples")) })
	var docs []any
	for i, label := range []any{"cafe", "Cafe", "café", "cafe ", nil, nil} {
		doc := bson.M{"id": i + 1}
		if i < 5 {
			doc["label"] = label // id 5 is explicitly null, id 6 omits the key.
		}
		if i < 2 {
			doc["instant_at"] = time.Unix(1730611800+3600*int64(i), 0)
			doc["wall_time"] = "2024-11-03T01:30:00"
		}
		docs = append(docs, doc)
	}
	if _, err := f.mongo.Collection("semantics_samples").InsertMany(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	f.mongoCommand(t, bson.D{{Key: "create", Value: semanticsView}, {Key: "viewOn", Value: "semantics_samples"},
		{Key: "pipeline", Value: mongo.Pipeline{stage("$project", bson.M{"_id": 0, "id": 1, "label": 1, "instant_at": 1, "wall_time": 1})}}})
	t.Cleanup(func() { f.cleanupMongo(t, stage("drop", semanticsView)) })
	f.mongoCommand(t, bson.D{{Key: "createRole", Value: "semantics_view_reader"}, {Key: "privileges", Value: bson.A{
		bson.M{"resource": bson.M{"db": target.Database, "collection": semanticsView}, "actions": bson.A{"find"}},
	}}, {Key: "roles", Value: bson.A{}}})
	t.Cleanup(func() { f.cleanupMongo(t, stage("dropRole", "semantics_view_reader")) })
	f.mongoCommand(t, bson.D{{Key: "grantRolesToUser", Value: target.Username}, {Key: "roles", Value: bson.A{"semantics_view_reader"}}})
	t.Cleanup(func() {
		f.cleanupMongo(t, bson.D{{Key: "revokeRolesFromUser", Value: target.Username}, {Key: "roles", Value: bson.A{"semantics_view_reader"}}})
	})

	var build struct{ Version string }
	if err := f.mongo.RunCommand(t.Context(), stage("buildInfo", 1)).Decode(&build); err != nil {
		t.Fatal(err)
	}
	specs, err := f.mongo.ListCollectionSpecifications(t.Context(), bson.M{"name": bson.M{"$in": bson.A{"semantics_samples", semanticsView}}})
	if err != nil || len(specs) != 2 {
		t.Fatal("cannot identify collection and view", err)
	}
	for _, s := range specs {
		if _, err := s.Options.LookupErr("collation"); err == nil {
			t.Fatalf("unexpected custom collation on %s: %s", s.Name, s.Options)
		}
	}
	t.Logf("server=%s, collection and view use default simple collation, read preference=%s", build.Version, target.ReadPreference)

	opts, err := mongoOptions(target)
	if err != nil {
		t.Fatal(err)
	}
	native, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = native.Disconnect(context.Background()) })
	base := native.Database(target.Database).Collection("semantics_samples")
	checkSemanticDenial(t, base.FindOne(t.Context(), bson.M{}).Err())
	_, err = base.UpdateOne(t.Context(), bson.M{"id": 0}, bson.M{"$set": bson.M{"label": "unchanged"}})
	checkSemanticDenial(t, err)
	view := native.Database(target.Database).Collection(semanticsView)
	client := semanticsClient(t, target, []string{"id", "label", "instant_at", "wall_time"})
	args := document{"target": target.Name, "database": target.Database, "collection": semanticsView}
	byID := stage("id", 1)
	for _, tc := range []struct {
		filter bson.M
		sort   bson.D
		order  string
		ids    []int
	}{
		{bson.M{"label": "cafe"}, byID, `{"id":1}`, []int{1}},
		{bson.M{"label": "cafe "}, byID, `{"id":1}`, []int{4}},
		{bson.M{"label": nil}, byID, `{"id":1}`, []int{5, 6}},
		{bson.M{"label": bson.M{"$ne": nil}}, byID, `{"id":1}`, []int{1, 2, 3, 4}},
		{bson.M{}, bson.D{{Key: "label", Value: 1}, {Key: "id", Value: 1}}, `{"label":1,"id":1}`, []int{5, 6, 2, 1, 4, 3}},
	} {
		cursor, err := view.Find(t.Context(), tc.filter, options.Find().SetSort(tc.sort).SetProjection(bson.M{"_id": 0, "id": 1}))
		if err != nil {
			t.Fatal(err)
		}
		var nativeRows []bson.M
		if err := cursor.All(t.Context(), &nativeRows); err != nil {
			t.Fatal(err)
		}
		var want []document
		for _, id := range tc.ids {
			want = append(want, document{"id": id})
		}
		checkSemanticResult(t, nativeRows, want)
		call := with(args, document{"filter": tc.filter, "sort": json.RawMessage(tc.order), "projection": document{"id": 1}})
		checkSemanticResult(t, client.call(t, target.Name, "mongo_find", call, true)["rows"], want)
	}
	nullable := with(args, document{"filter": document{"id": document{"$gte": 5}}, "sort": document{"id": 1}, "projection": document{"id": 1, "label": 1}})
	checkSemanticResult(t, client.call(t, target.Name, "mongo_find", nullable, true)["rows"], []document{{"id": 5, "label": nil}, {"id": 6}})

	// Sorting by the distinct group key gives each group a unique position.
	group := bson.M{"_id": "$label", "n": bson.M{"$sum": 1}}
	c, err := view.Aggregate(t.Context(), mongo.Pipeline{stage("$group", group), stage("$sort", stage("_id", 1))})
	if err != nil {
		t.Fatal(err)
	}
	var nativeGroups []bson.M
	if err := c.All(t.Context(), &nativeGroups); err != nil {
		t.Fatal(err)
	}
	wantGroups := []document{{"_id": nil, "n": 2}, {"_id": "Cafe", "n": 1}, {"_id": "cafe", "n": 1}, {"_id": "cafe ", "n": 1}, {"_id": "café", "n": 1}}
	checkSemanticResult(t, nativeGroups, wantGroups)
	call := with(args, document{"pipeline": []document{{"$group": group}, {"$sort": document{"_id": 1}}}})
	checkSemanticResult(t, client.call(t, target.Name, "mongo_aggregate", call, true)["rows"], wantGroups)
	checkMongoClock(t, target, client, args, view)
	checkBoundaryAudit(t, client, semanticsView)
}

func checkMongoClock(t *testing.T, target *Target, client *stdioClient, args document, view *mongo.Collection) {
	t.Helper()
	for i, epoch := range []int64{1730611800, 1730615400} {
		var native struct {
			Instant bson.DateTime `bson:"instant_at"`
			Wall    string        `bson:"wall_time"`
		}
		err := view.FindOne(t.Context(), bson.M{"id": i + 1}).Decode(&native)
		if err != nil || int64(native.Instant) != epoch*1000 || native.Wall != "2024-11-03T01:30:00" {
			t.Fatalf("native id=%d: %+v error=%v", i+1, native, err)
		}
	}
	for _, tc := range []struct {
		filter bson.M
		n      int64
	}{
		{bson.M{"label": bson.M{"$type": "null"}}, 1},
		{bson.M{"label": bson.M{"$exists": false}}, 1},
		{bson.M{"instant_at": time.Unix(1730611800, 0)}, 1},
		{bson.M{"instant_at": "2024-11-03T05:30:00"}, 0},
	} {
		if n, err := view.CountDocuments(t.Context(), tc.filter); err != nil || n != tc.n {
			t.Fatalf("native filter %v: got %d want %d (%v)", tc.filter, n, tc.n, err)
		}
	}
	dateFilter := with(args, document{"filter": document{"instant_at": "2024-11-03T05:30:00"}})
	checkJSON(t, client.call(t, target.Name, "mongo_count", dateFilter, true)["count"], "0")
	typed := with(args, document{"filter": document{"instant_at": document{"$eq": document{"$date": "2024-11-03T05:30:00Z"}}}})
	client.call(t, target.Name, "mongo_count", typed, false)
	call := with(args, document{"filter": document{"id": document{"$lte": 2}}, "sort": document{"id": 1},
		"projection": document{"id": 1, "instant_at": 1, "wall_time": 1}})
	for range 2 {
		checkSemanticResult(t, client.call(t, target.Name, "mongo_find", call, true)["rows"], []document{
			{"id": 1, "instant_at": "2024-11-03T05:30:00", "wall_time": "2024-11-03T01:30:00"},
			{"id": 2, "instant_at": "2024-11-03T06:30:00", "wall_time": "2024-11-03T01:30:00"},
		})
	}
}
