//go:build replica && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.mongodb.org/mongo-driver/v2/mongo/writeconcern"
)

const (
	replicaPrimary   = "localhost:59195"
	replicaSecondary = "localhost:59196"
)

func replicaClient(t *testing.T, opts *options.ClientOptions) *mongo.Client {
	t.Helper()
	c, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Disconnect(context.Background()) })
	return c
}

func memberCommand(t *testing.T, db *mongo.Database, cmd bson.D, dst any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := db.RunCommand(ctx, cmd, options.RunCmd().SetReadPreference(readpref.Nearest())).Decode(dst); err != nil {
		t.Fatalf("%s: %v", cmd[0].Key, err)
	}
}

// Read each member directly. Wait for its actual replica state before probing.
func memberState(t *testing.T, admin *mongo.Database, address string, want int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var s struct {
			MyState, WriteMajorityCount int
			Members                     []struct {
				Name string
				Self bool
			}
		}
		memberCommand(t, admin, stage("replSetGetStatus", 1), &s)
		for _, member := range s.Members {
			if member.Self && member.Name == address && s.MyState == want && s.WriteMajorityCount == 1 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected member %s in state %d with write majority 1, got %+v", address, want, s)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type memberLog struct {
	TotalLinesWritten int `bson:"totalLinesWritten"`
	Log               []string
}

func readMemberLog(t *testing.T, admin *mongo.Database) memberLog {
	t.Helper()
	var result memberLog
	memberCommand(t, admin, stage("getLog", "global"), &result)
	return result
}

// mongoCommand puts the MCP request ID in the aggregate command's comment.
// Each getLog connection is fixed to one member. Only the aggregate issued
// by the production process can provide the matching request ID.
func memberReads(t *testing.T, admin *mongo.Database, address string, since int) map[string]int {
	t.Helper()
	result := readMemberLog(t, admin)
	// getLog keeps only recent events. A zero count proves nothing unless every
	// line written since the first probe is still in the window.
	written := result.TotalLinesWritten - since
	if written < 0 || written > len(result.Log) {
		t.Fatalf("%s: getLog window holds %d lines but %d were written since the first probe", address, len(result.Log), written)
	}
	t.Logf("%s: %d log lines since the first probe, all within the %d-line window (total %d)", address, written, len(result.Log), result.TotalLinesWritten)
	counts := map[string]int{}
	for _, line := range result.Log {
		var record struct {
			Attr struct {
				AppName string
				Command struct {
					Aggregate, Comment string
				}
			}
		}
		// Other log events can use a non-document 'command' attribute.
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		if record.Attr.AppName == "meter-mcp" && record.Attr.Command.Aggregate == "readings" && record.Attr.Command.Comment != "" {
			counts[record.Attr.Command.Comment]++
		}
	}
	return counts
}

type replicaProbe struct {
	phase, id, outcome string
	present            bool
	start, end         time.Duration
}

func TestMongoReplicaFreshness(t *testing.T) {
	dir := os.Getenv("DB_MCP_REPLICA_RUN")
	if dir == "" {
		t.Fatal("run services/db-mcp/replica/run.sh")
	}
	catalogPath := filepath.Join(dir, "private", "catalog.toml")
	catalog, err := LoadCatalog(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	target := catalog.byName["replica-mongo"]
	if target == nil || target.Host != "localhost" || target.Port != 59195 || target.ReplicaSet != "freshness" ||
		target.TLS != "verify" || target.ReadPreference != "secondary" {
		t.Fatal("expected the disposable TLS replica fixture")
	}
	tlsConfig, err := target.tlsConfig()
	if err != nil {
		t.Fatal(err)
	}
	pass, err := os.ReadFile(filepath.Join(dir, "private", "owner"))
	if err != nil {
		t.Fatal(err)
	}
	owner := func(address string) *mongo.Client {
		return replicaClient(t, options.Client().SetHosts([]string{address}).SetDirect(true).SetTLSConfig(tlsConfig).
			SetAuth(options.Credential{AuthSource: "admin", Username: "replica_owner", Password: strings.TrimSpace(string(pass))}).
			SetTimeout(5*time.Second))
	}
	writer, secondary := owner(replicaPrimary), owner(replicaSecondary).Database("admin")
	primary := writer.Database("admin")
	memberState(t, primary, replicaPrimary, 1)
	memberState(t, secondary, replicaSecondary, 2)
	var build struct{ Version string }
	memberCommand(t, primary, stage("buildInfo", 1), &build)
	t.Logf("MongoDB %s; primary=%s, secondary=%s, write majority=1", build.Version, replicaPrimary, replicaSecondary)

	nativeOpts, err := mongoOptions(target)
	if err != nil {
		t.Fatal(err)
	}
	native := replicaClient(t, nativeOpts.SetDirect(true).SetReadPreference(readpref.Primary())).Database(target.Database)
	ctx := t.Context()
	base := native.Collection("meter_events")
	var denied mongo.ServerError
	if err := base.FindOne(ctx, bson.D{}).Err(); !errors.As(err, &denied) || !denied.HasErrorCode(13) {
		t.Fatal("expected native base read denial", err)
	}
	if _, err := base.UpdateOne(ctx, bson.M{"_id": "absent"}, stage("$set", bson.M{"station": "unused"})); !errors.As(err, &denied) || !denied.HasErrorCode(13) {
		t.Fatal("expected native write denial", err)
	}

	client := connectTestClient(t, exec.Command(filepath.Join(dir, "mlp-db-mcp"), "--catalog", catalogPath))
	marker := "replica-" + bson.NewObjectID().Hex()
	filter := bson.M{"station": marker}
	args := document{"target": target.Name, "database": target.Database, "collection": "readings",
		"filter": filter, "projection": document{"station": 1}}
	var probes []replicaProbe
	probe := func(phase string, origin time.Time) replicaProbe {
		start := time.Since(origin)
		res, err := client.session.CallTool(ctx, &mcp.CallToolParams{Name: "mongo_find", Arguments: args})
		end := time.Since(origin)
		outcome := "ok"
		if res != nil && res.IsError {
			outcome = "unavailable" // No eligible secondary during maintenance.
		}
		doc := client.checkResult(t, target.Name, "mongo_find", outcome, res, err)
		p := replicaProbe{phase: phase, id: doc["request_id"].(string), outcome: outcome, start: start, end: end}
		if outcome == "ok" {
			rows := doc["rows"].([]any)
			if len(rows) > 1 || (len(rows) == 1 && rows[0].(map[string]any)["station"] != marker) {
				t.Fatalf("unexpected marker result: %v", rows)
			}
			p.present = len(rows) == 1
		}
		probes = append(probes, p)
		return p
	}
	primaryLogStart, secondaryLogStart := readMemberLog(t, primary).TotalLinesWritten, readMemberLog(t, secondary).TotalLinesWritten
	if p := probe("before-write", time.Now()); p.outcome != "ok" || p.present {
		t.Fatal("expected a successful pre-write miss")
	}
	wc := writeconcern.Journaled()
	wc.W = "majority"
	events := writer.Database(target.Database).Collection("meter_events", options.Collection().SetWriteConcern(wc))
	if _, err := events.InsertOne(ctx, bson.M{"_id": marker, "station": marker}); err != nil {
		t.Fatal(err)
	}
	ack := time.Now()
	for {
		p := probe("after-ack", ack)
		if p.outcome != "ok" {
			t.Fatal("healthy secondary read failed")
		}
		if p.end >= 10*time.Second {
			t.Fatal("marker did not become visible within the observation window")
		}
		if p.present {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	maintenance := func(enabled bool) {
		memberCommand(t, secondary, stage("replSetMaintenance", enabled), &bson.M{})
	}
	maintenance(true)
	memberState(t, secondary, replicaSecondary, 3) // RECOVERING rejects reads.
	memberState(t, primary, replicaPrimary, 1)
	if err := native.Collection("readings").FindOne(ctx, filter).Err(); err != nil {
		t.Fatal("independent primary view read during interruption", err)
	}
	if p := probe("interrupted", time.Now()); p.outcome != "unavailable" {
		t.Fatal("strict secondary read succeeded during maintenance")
	}

	maintenance(false)
	restored := time.Now()
	for {
		p := probe("after-release", restored)
		if p.end >= 25*time.Second {
			t.Fatal("ordinary MCP reads did not recover within the observation window")
		}
		if p.outcome == "ok" {
			if !p.present {
				t.Fatal("first ordinary read after recovery lost the marker")
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	memberState(t, secondary, replicaSecondary, 2)
	primaryIDs := memberReads(t, primary, replicaPrimary, primaryLogStart)
	secondaryIDs := memberReads(t, secondary, replicaSecondary, secondaryLogStart)
	for _, p := range probes {
		onPrimary, onSecondary := primaryIDs[p.id], secondaryIDs[p.id]
		t.Logf("%s id=%s outcome=%s marker=%t start=%s end=%s call=%s primary=%d secondary=%d",
			p.phase, p.id, p.outcome, p.present, p.start.Round(time.Microsecond), p.end.Round(time.Microsecond),
			(p.end - p.start).Round(time.Microsecond), onPrimary, onSecondary)
		if onPrimary != 0 || (p.outcome == "ok" && onSecondary != 1) || (p.phase == "interrupted" && onSecondary != 0) {
			t.Fatalf("unexpected serving member for %s", p.id)
		}
	}
	client.checkAudit(t)
}
