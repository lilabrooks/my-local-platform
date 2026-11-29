//go:build integration

package pilot

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPackagedPilot(t *testing.T) {
	engine, err := ParseEngine(os.Getenv("PILOT_ENGINE"))
	if err != nil {
		t.Fatal(err)
	}
	tool, countArgs, excludedArgs := fixtureRead(engine)
	port, err := strconv.Atoi(os.Getenv("PILOT_TEST_PORT"))
	if err != nil {
		t.Fatal("run the packaged pilot rehearsal")
	}
	var routerLog, executorLog bytes.Buffer
	lookups := 0
	e := Executor{Engine: engine, Tools: newTools(t), Account: testAccount, ReaderRole: testReader, Host: "127.0.0.1", Port: port,
		CAFile: os.Getenv("PILOT_TEST_CA"), Audit: dbmcp.NewAuditSink(&executorLog), Password: func(context.Context) (string, error) {
			lookups++
			b, err := os.ReadFile(os.Getenv("PILOT_TEST_READER"))
			return string(b), err
		}}
	r, err := NewRouter(e.Tools, engine, testAccount, testReader, testObserver, e.Handle, &routerLog)
	if err != nil {
		t.Fatal(err)
	}
	var sessions func(string) *mcp.ClientSession
	transport := "in-process"
	if binary := os.Getenv("PILOT_TEST_BRIDGE"); binary != "" {
		sessions = stdioFixture(t, r, binary)
		transport = "compiled stdio"
	} else {
		sessions = signedHarness(t, r)
	}
	reader, observer := sessions(testReader), sessions(testObserver)
	readerARN := urlEvent(testReader, "whoami", "{}").RequestContext.Authorizer.IAM.UserARN
	observerARN := urlEvent(testObserver, "whoami", "{}").RequestContext.Authorizer.IAM.UserARN
	readerID := toolCall(t, reader, "whoami", "{}", "ok")
	observerID := toolCall(t, observer, "whoami", "{}", "ok")
	if readerID["user"] != readerARN || observerID["user"] != observerARN ||
		readerID["transport"] != "aws-iam" || observerID["transport"] != "aws-iam" {
		t.Fatal("the two signed identities did not match their fixture credentials")
	}
	readerList := toolCall(t, reader, "list_targets", "{}", "ok")
	observerList := toolCall(t, observer, "list_targets", "{}", "ok")
	expected, _ := json.Marshal([]map[string]string{{"target": engine.Target(), "engine": string(engine), "environment": "test"}})
	readerTargets, _ := json.Marshal(readerList["targets"])
	observerTargets, _ := json.Marshal(observerList["targets"])
	if !bytes.Equal(readerTargets, expected) || string(observerTargets) != "[]" {
		t.Fatal("incorrect discovery scope")
	}
	count := toolCall(t, reader, tool, countArgs, "ok")
	if !hasKnownCount(engine, count) {
		t.Fatal("expected 32 ready readings")
	}
	observerDenial := toolCall(t, observer, tool, countArgs, "denied")
	other := MySQL
	if engine == MySQL {
		other = Postgres
	}
	crossDenial := toolCall(t, reader, tool, strings.Replace(countArgs, engine.Target(), other.Target(), 1), "denied")
	if lookups != 1 {
		t.Fatal("observer or other target reached reader credential")
	}
	counts := checkDataset(t, engine, reader, readerARN, tool)
	refusal := toolCall(t, reader, tool, excludedArgs, "refused")

	// Allow the same object in a test catalog while retaining the database user's real grants.
	password, err := e.Password(t.Context())
	if err != nil {
		t.Fatal("fixture reader credential unavailable")
	}
	catalog, err := dbmcp.NewPilotReader(string(engine), engine.Target(), e.Host, e.Port, e.CAFile, password)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Targets[0].Objects["meter_events"] = []string{"watts"}
	nativeRouter, err := NewRouter(e.Tools, engine, testAccount, testReader, testObserver, func(ctx context.Context, call Invocation) (json.RawMessage, error) {
		return e.Tools.Execute(ctx, catalog, e.Audit.Reserve(), call.Caller, call.RequestID, call.Tool, call.Arguments)
	}, &routerLog)
	if err != nil {
		t.Fatal(err)
	}
	nativeDenial := toolCall(t, signedHarness(t, nativeRouter)(testReader), tool, excludedArgs, "denied")
	if nativeDenial["message"] != "The configured database reader lacks permission for this operation." {
		t.Fatal("unexpected public error for a native grant denial")
	}
	trustedCA, certifiedHost := e.CAFile, e.Host
	e.CAFile = os.Getenv("PILOT_TEST_OTHER_CA")
	wrongCA := toolCall(t, reader, tool, countArgs, "unavailable")
	e.CAFile = trustedCA
	afterCA := toolCall(t, reader, tool, countArgs, "ok")
	if !hasKnownCount(engine, afterCA) {
		t.Fatal("restoring the trusted CA did not recover the count of 32")
	}
	alias := os.Getenv("PILOT_TEST_WRONG_HOST")
	if alias == "" {
		alias = "localhost"
	}
	checkSameDatabaseEndpoint(t, alias, certifiedHost, port)
	if transport == "in-process" {
		checkPeerCertificate(t, engine, certifiedHost, port, trustedCA, alias)
	}
	e.Host = alias
	wrongName := toolCall(t, reader, tool, countArgs, "unavailable")
	e.Host = certifiedHost
	afterName := toolCall(t, reader, tool, countArgs, "ok")
	if !hasKnownCount(engine, afterName) {
		t.Fatal("restoring the certified host did not recover the count of 32")
	}
	wantExecutor := map[string]auditIdentity{
		count["request_id"].(string):        {readerARN, tool, "ok"},
		refusal["request_id"].(string):      {readerARN, tool, "refused"},
		nativeDenial["request_id"].(string): {readerARN, tool, "denied"},
		wrongCA["request_id"].(string):      {readerARN, tool, "unavailable"},
		afterCA["request_id"].(string):      {readerARN, tool, "ok"},
		wrongName["request_id"].(string):    {readerARN, tool, "unavailable"},
		afterName["request_id"].(string):    {readerARN, tool, "ok"},
	}
	for id, event := range counts {
		wantExecutor[id] = event
	}
	assertReadAudit(t, &executorLog, wantExecutor)
	wantRouter := maps.Clone(wantExecutor)
	wantRouter[readerID["request_id"].(string)] = auditIdentity{readerARN, "whoami", "ok"}
	wantRouter[observerID["request_id"].(string)] = auditIdentity{observerARN, "whoami", "ok"}
	wantRouter[readerList["request_id"].(string)] = auditIdentity{readerARN, "list_targets", "ok"}
	wantRouter[observerList["request_id"].(string)] = auditIdentity{observerARN, "list_targets", "ok"}
	wantRouter[crossDenial["request_id"].(string)] = auditIdentity{readerARN, tool, "denied"}
	wantRouter[observerDenial["request_id"].(string)] = auditIdentity{observerARN, tool, "denied"}
	assertReadAudit(t, &routerLog, wantRouter)
	for _, log := range []string{routerLog.String(), executorLog.String()} {
		if strings.Contains(log, "SELECT") || strings.Contains(log, `"ready"`) ||
			strings.Contains(log, "[[32]]") || strings.Contains(log, `"count":32`) || strings.Contains(log, "scale-07") ||
			strings.Contains(log, "[[131136]]") || strings.Contains(log, `"count":131136`) {
			t.Fatal("query payload appears in audit")
		}
	}
	t.Logf("%s (%s): reader 32, observer and cross-target denied before secret access, catalog refusal and native denial; unrelated CA unavailable then 32; wrong hostname unavailable then 32; audits matched", engine, transport)
}

// Require the alias to reach the certified IPv4 endpoint. Some hosts also
// resolve localhost to ::1. It must not serve another listener at this port.
func checkSameDatabaseEndpoint(t *testing.T, alias, certifiedHost string, port int) {
	t.Helper()
	ips, err := net.DefaultResolver.LookupIPAddr(t.Context(), alias)
	if err != nil || len(ips) == 0 {
		t.Fatal("the test database alias did not resolve")
	}
	want := net.JoinHostPort(certifiedHost, strconv.Itoa(port))
	var reached bool
	for _, ip := range ips {
		if !ip.IP.IsLoopback() {
			t.Fatal("test database alias resolved outside loopback")
		}
		endpoint := net.JoinHostPort(ip.IP.String(), strconv.Itoa(port))
		conn, err := net.DialTimeout("tcp", endpoint, time.Second)
		if err != nil {
			continue
		}
		peer := conn.RemoteAddr().String()
		_ = conn.Close()
		if peer != want {
			t.Fatal("test database alias reached a different socket")
		}
		reached = true
	}
	if !reached {
		t.Fatal("test database alias could not reach the certified socket")
	}
}

// The application suppresses driver-level TLS errors. Independently verify
// the leaf actually presented on this socket with the same root and identities.
func checkPeerCertificate(t *testing.T, engine Engine, host string, port int, ca, alias string) {
	t.Helper()
	args := []string{"s_client", "-brief", "-verify_return_error", "-CAfile", ca, "-connect", net.JoinHostPort(host, strconv.Itoa(port))}
	if engine != MongoDB {
		args = append(args, "-starttls", string(engine))
	}
	verify := func(option, identity string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		params := append(append([]string{}, args...), option, identity)
		out, err := exec.CommandContext(ctx, "openssl", params...).CombinedOutput()
		return string(out), err
	}
	if out, err := verify("-verify_ip", host); err != nil || !strings.Contains(out, "Verification: OK") {
		t.Fatal("native TLS failed to verify the certificate on the reachable socket")
	}
	if out, err := verify("-verify_hostname", alias); err == nil || !strings.Contains(out, "hostname mismatch") {
		t.Fatal("native TLS did not report the expected hostname mismatch on that same socket")
	}
}

// Read the canonical fixture before its owner can append the optional local cohort.
// Both client transports use the same production router and view-only executor.
func checkDataset(t *testing.T, engine Engine, reader *mcp.ClientSession, caller, tool string) map[string]auditIdentity {
	t.Helper()
	type sample struct {
		label  string
		where  string
		filter map[string]any
		want   int
	}
	var samples []sample
	switch os.Getenv("PILOT_TEST_DATASET") {
	case "", "canonical":
		samples = []sample{{"total", "", nil, 64}}
	case "scale":
		samples = []sample{
			{"total", "", nil, 131136},
			{"appended", " WHERE state='scale'", map[string]any{"state": "scale"}, 131072},
			{"scale-07", " WHERE station='scale-07'", map[string]any{"station": "scale-07"}, 8192},
			{"sequence 81", " WHERE sequence_no=81", map[string]any{"sequence_no": 81}, 1},
		}
	default:
		t.Fatal("expected the canonical or scale rehearsal dataset")
	}
	receipts := make(map[string]auditIdentity, len(samples))
	for _, s := range samples {
		args := map[string]any{"target": engine.Target(), "database": "meter_demo"}
		if engine == MongoDB {
			args["collection"] = "readings"
			if s.filter != nil {
				args["filter"] = s.filter
			}
		} else {
			args["sql"] = "SELECT COUNT(*) FROM readings" + s.where
		}
		payload, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		result := toolCall(t, reader, tool, string(payload), "ok")
		if !hasFixtureCount(engine, result, s.want) {
			t.Fatalf("%s: expected count %d", s.label, s.want)
		}
		receipts[result["request_id"].(string)] = auditIdentity{caller, tool, "ok"}
		t.Logf("signed %s count = %d", s.label, s.want)
	}
	return receipts
}

type auditIdentity struct{ caller, operation, outcome string }

func assertReadAudit(t *testing.T, log *bytes.Buffer, want map[string]auditIdentity) {
	t.Helper()
	got := map[string]auditIdentity{}
	for line := range bytes.Lines(log.Bytes()) {
		var event auditEvent
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		if _, duplicate := got[event.RequestID]; duplicate || !requestIDPattern.MatchString(event.RequestID) || event.AuditState != "" {
			t.Fatal("invalid or duplicate read audit event")
		}
		got[event.RequestID] = auditIdentity{event.Caller, event.Operation, event.Outcome}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("read audit outcomes %v, want %v", got, want)
	}
}

// The disposable Linux fixture maps this hostname to its own loopback interface.
// The production CLI uses its ordinary HTTPS URL validation and SigV4 signer.
// Only the test process trusts this independent, temporary HTTPS certificate.
func stdioFixture(t *testing.T, router *Router, binary string) func(string) *mcp.ClientSession {
	t.Helper()
	const host = "rehearsal.lambda-url.us-east-1.on.aws"
	ips, err := net.DefaultResolver.LookupHost(t.Context(), host)
	if err != nil || len(ips) != 1 || ips[0] != "127.0.0.1" {
		t.Fatal("the rehearsal URL must resolve only to this fixture's loopback")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:443")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: signedHandler(router), ReadHeaderTimeout: 5 * time.Second}
	cert, key := os.Getenv("PILOT_TEST_URL_CERT"), os.Getenv("PILOT_TEST_URL_KEY")
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(listener, cert, key) }()
	t.Cleanup(func() {
		_ = srv.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Errorf("test HTTPS endpoint: %v", err)
		}
	})
	return func(role string) *mcp.ClientSession {
		key := fixtureKey(role)
		cmd := exec.CommandContext(t.Context(), binary, "--aws-url", "https://"+host)
		cmd.Env = []string{"MLP_USE_REAL_AWS=1", "AWS_REGION=us-east-1", "AWS_EC2_METADATA_DISABLED=true",
			"AWS_ACCESS_KEY_ID=" + key.AccessKeyID, "AWS_SECRET_ACCESS_KEY=" + key.SecretAccessKey,
			"AWS_SESSION_TOKEN=" + key.SessionToken, "SSL_CERT_FILE=" + cert, "NO_PROXY=*"}
		cli := mcp.NewClient(&mcp.Implementation{Name: "local-pilot", Version: "1"}, nil)
		session, err := cli.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
}
