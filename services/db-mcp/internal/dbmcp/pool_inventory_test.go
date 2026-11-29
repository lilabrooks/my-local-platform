//go:build integration && unix

package dbmcp

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestDemoPoolInventory(t *testing.T) {
	for _, target := range demoCatalog(t).Targets {
		t.Run(target.Engine, func(t *testing.T) {
			p := newReadPools(1, 1)
			defer p.close()
			for _, id := range []string{fixtureRequestID("inventory-first"), fixtureRequestID("inventory-second")} {
				var err error
				if target.Engine == "mongodb" {
					_, err = p.readMongo(t.Context(), target, &auditRecord{ID: id}, "readings", mongo.Pipeline{}, 1, false)
				} else {
					_, err = p.readSQL(t.Context(), target, &auditRecord{ID: id}, statement{text: "SELECT COUNT(*) FROM readings"}, false)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			h, release, err := p.acquire(target, &auditRecord{})
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if h.data != nil {
				stats := h.data.Stats()
				if stats.MaxOpenConnections != 1 || stats.Idle != 1 || stats.InUse != 0 {
					t.Fatal("unexpected warm SQL pool", stats)
				}
				if h.control != nil {
					c := h.control.Stats()
					if c.MaxOpenConnections != 1 || c.OpenConnections != 0 {
						t.Fatal("unexpected warm cancellation pool", c)
					}
				}
				t.Log("one idle data session, zero in use after two reads; MySQL control is capped at one and opens only on cancellation")
				return
			}
			// With one data slot, hello returns the actual socket ID used by this
			// authenticated client. The fixture owner lists all app-tagged sockets.
			var hello struct {
				ID int64 `bson:"connectionId"`
			}
			if err := h.client.Database("admin").RunCommand(t.Context(), bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil || hello.ID == 0 {
				t.Fatal("identify data socket", err)
			}
			owner := newBaselineObserver(t, t.Context(), target)
			cursor, err := owner.mongo.Database("admin").Aggregate(t.Context(), mongo.Pipeline{
				stage("$currentOp", bson.D{{Key: "allUsers", Value: true}, {Key: "idleConnections", Value: true}}),
				stage("$match", stage("appName", "meter-mcp")),
				stage("$project", bson.D{{Key: "_id", Value: 0}, {Key: "connectionId", Value: 1}}),
			})
			if err != nil {
				t.Fatal(err)
			}
			var connections []struct {
				ID int64 `bson:"connectionId"`
			}
			if err = cursor.All(t.Context(), &connections); err != nil {
				t.Fatal(err)
			}
			data := 0
			for _, c := range connections {
				if c.ID == hello.ID {
					data++
				}
			}
			if data != 1 || len(connections) != 3 {
				t.Fatalf("standalone tagged sockets %d, authenticated data sockets %d", len(connections), data)
			}
			t.Log("one authenticated data socket and two monitoring sockets on the single MongoDB member")
		})
	}
}
