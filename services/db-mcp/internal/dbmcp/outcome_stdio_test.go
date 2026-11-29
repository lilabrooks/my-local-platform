package dbmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/topology"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/xoptions"
)

func cursorReply(id int64, values ...string) bson.D {
	batch := bson.A{}
	for _, value := range values {
		batch = append(batch, stage("station", value))
	}
	return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.D{
		{Key: "id", Value: id}, {Key: "ns", Value: "meter_demo.readings"}, {Key: "firstBatch", Value: batch},
	}}}
}

func mongoFailure(code int32) bson.D {
	return bson.D{{Key: "ok", Value: 0}, {Key: "code", Value: code}, {Key: "errmsg", Value: nativeMarker}}
}

type unavailableDialer struct{}

func (unavailableDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New(nativeMarker)
}

func installOutcomeMongo(t *testing.T, tools *Tools, target *Target, opts *options.ClientOptions) {
	t.Helper()
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	installOutcomePool(t, tools, target, &pooledTarget{client: client, preference: readpref.Primary()})
}

func setupOutcomeFixtures(t *testing.T, tools *Tools) (*Catalog, func()) {
	t.Helper()
	cat := demoCatalog(t)
	for _, target := range cat.Targets {
		target.passwordValue = "fixture-outcome-credential"
	}
	copyTarget := func(source, name string) *Target {
		target := *cat.byName[source]
		target.Name = name
		cat.Targets = append(cat.Targets, &target)
		cat.byName[name] = &target
		return &target
	}
	pg := func(code string) error { return &pgconn.PgError{Code: code, Message: nativeMarker} }
	installOutcomeSQL(t, tools, cat.byName["demo-postgres"], nil,
		sqlReply{afterRow: pg("XX001")}, sqlReply{}, sqlReply{afterRow: pg("XX002")}, sqlReply{},
		sqlReply{queryErr: pg("57014")}, sqlReply{queryErr: pg("42501")}, sqlReply{queryErr: context.Canceled})
	installOutcomeSQL(t, tools, cat.byName["demo-mysql"], nil,
		sqlReply{afterRow: &mysql.MySQLError{Number: 1712, Message: nativeMarker}}, sqlReply{})
	installOutcomeSQL(t, tools, copyTarget("demo-postgres", "peer"), nil, make([]sqlReply, 5)...)
	for _, engine := range []string{"postgres", "mysql"} {
		target := copyTarget("demo-"+engine, "connect-"+engine)
		installOutcomeSQL(t, tools, target, fmt.Errorf("%s: %w", nativeMarker, context.DeadlineExceeded))
	}
	installOutcomeSQL(t, tools, copyTarget("demo-postgres", "quota"), pg("53300"))
	full := copyTarget("demo-postgres", "occupied")
	installOutcomeSQL(t, tools, full, nil)
	_, release, err := tools.pools.acquire(full, &auditRecord{})
	if err != nil {
		t.Fatal(err)
	}

	// The cursor contains two valid BSON documents. Only the test decoder
	// rejects the marked second value; no malformed input or disk damage.
	registry := bson.NewRegistry()
	docType := reflect.TypeFor[bson.D]()
	ordinary, err := registry.LookupDecoder(docType)
	if err != nil {
		t.Fatal(err)
	}
	registry.RegisterTypeDecoder(docType, bson.ValueDecoderFunc(func(ctx bson.DecodeContext, r bson.ValueReader, v reflect.Value) error {
		if err := ordinary.DecodeValue(ctx, r, v); err != nil {
			return err
		}
		doc := v.Interface().(bson.D)
		if len(doc) == 1 && doc[0].Key == "fixture_decode_error" {
			return errors.New(nativeMarker)
		}
		return nil
	}))
	decode := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.D{
		{Key: "id", Value: int64(0)}, {Key: "ns", Value: "meter_demo.readings"},
		{Key: "firstBatch", Value: bson.A{stage("station", storedMarker), stage("fixture_decode_error", true)}},
	}}}
	deployment := drivertest.NewMockDeployment(cursorReply(1, storedMarker), mongoFailure(43),
		stage("ok", 1), cursorReply(0, controlValue), decode, cursorReply(0, controlValue), mongoFailure(50), mongoFailure(13))
	opts := options.Client().SetRetryReads(false).SetRegistry(registry)
	if err := xoptions.SetInternalClientOptions(opts, "deployment", deployment); err != nil {
		t.Fatal(err)
	}
	installOutcomeMongo(t, tools, cat.byName["demo-mongo"], opts)
	// The real selector expires against a dialer that opens no sockets.
	unreachable := options.Client().SetDialer(unavailableDialer{}).SetServerSelectionTimeout(100 * time.Millisecond)
	installOutcomeMongo(t, tools, copyTarget("demo-mongo", "select-mongo"), unreachable)
	return cat, release
}

func TestOutcomeStdioChild(t *testing.T) {
	if os.Getenv("MLP_OUTCOME_STDIO_CHILD") == "" {
		t.Skip("subprocess entry point")
	}
	tools, err := LoadTools()
	if err != nil {
		t.Fatal(err)
	}
	catalog, release := setupOutcomeFixtures(t, tools)
	err = tools.LocalServer(catalog, "fixture-user", os.Stderr).Run(context.Background(), &mcp.StdioTransport{})
	release()
	tools.Close()
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestOutcomesOverStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestOutcomeStdioChild$")
	cmd.Env = append(os.Environ(), "MLP_OUTCOME_STDIO_CHILD=1", "DB_MCP_MAX_IN_FLIGHT=2", "DB_MCP_POOL_SIZE=1")
	client := connectTestClient(t, cmd)
	read := func(target, want string) {
		t.Helper()
		args := document{"target": target, "database": "meter_demo"}
		tool := "run_sql"
		if strings.HasSuffix(target, "mongo") {
			tool = "mongo_find"
			args["collection"] = "readings"
			args["filter"] = document{"state": "fixture-bound-value"}
		} else {
			args["sql"] = "SELECT station FROM readings WHERE state = ?"
			args["params"] = []string{"fixture-bound-value"}
		}
		body := client.callOutcome(t, target, tool, args, want)
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		CheckOutcomeRedaction(t, string(raw))
		if want == "ok" {
			rows, _ := json.Marshal(body["rows"])
			if string(rows) != `[["fixture-control-value"]]` && string(rows) != `[{"station":"fixture-control-value"}]` {
				t.Fatalf("control read on %s: %s", target, rows)
			}
		} else if len(body) != 4 || body["rows"] != nil || body["message"] == nil {
			t.Fatalf("unexpected failure envelope for %s: %s", target, raw)
		} else if want == "unavailable" && body["message"] != "The database operation could not complete." {
			t.Fatal("unexpected unavailable message")
		}
	}
	for _, target := range []string{"demo-postgres", "demo-postgres", "demo-mysql", "demo-mongo", "demo-mongo"} {
		read(target, "unavailable")
		read(target, "ok")
		read("peer", "ok")
	}
	read("connect-postgres", "unavailable")
	read("connect-mysql", "unavailable")
	read("select-mongo", "unavailable")
	read("quota", "busy")
	read("occupied", "busy")
	read("demo-postgres", "timeout")
	read("demo-postgres", "denied")
	read("demo-postgres", "canceled")
	read("demo-mongo", "timeout")
	read("demo-mongo", "denied")
	for _, event := range client.checkAudit(t) {
		if event.Outcome != "ok" && event.Rows != nil {
			t.Fatal("failed read recorded returned rows")
		}
		if event.DBAdmitted == nil || *event.DBAdmitted != (event.Target != "occupied") {
			t.Fatal("audit lost the distinction between admission and a backend failure")
		}
	}
	log, err := os.ReadFile(client.logs.Name())
	if err != nil {
		t.Fatal(err)
	}
	CheckOutcomeRedaction(t, string(log))
	if strings.Contains(string(log), controlValue) {
		t.Fatal("a control row reached the audit")
	}
}

// CheckOutcomeRedaction checks the same markers on stdio and the signed path.
func CheckOutcomeRedaction(t *testing.T, text string) {
	t.Helper()
	for _, marker := range []string{nativeMarker, storedMarker, "fixture-outcome-credential", "fixture-bound-value",
		"fixture-only-signing-material", "fixture-token", "SELECT "} {
		if strings.Contains(text, marker) {
			t.Fatal("fixture content reached an outcome or audit receipt")
		}
	}
}

func TestObservedFailurePhase(t *testing.T) {
	deadline, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{topology.ServerSelectionError{Wrapped: context.DeadlineExceeded}, "unavailable"},
		{topology.WaitQueueTimeoutError{Wrapped: context.DeadlineExceeded}, "unavailable"},
		{errors.Join(errSQLConnect, &pgconn.PgError{Code: "53300"}), "busy"},
		{&pgconn.PgError{Code: "42501"}, "denied"},
		{&mysql.MySQLError{Number: 1317}, "timeout"},
		{context.DeadlineExceeded, "timeout"},
	} {
		if code, _ := publicError(deadline, tc.err); code != tc.want {
			t.Errorf("%T: got %s, want %s", tc.err, code, tc.want)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if code, _ := publicError(canceled, &mysql.MySQLError{Number: 1317}); code != "canceled" {
		t.Errorf("observed caller cancellation: %s", code)
	}
}
