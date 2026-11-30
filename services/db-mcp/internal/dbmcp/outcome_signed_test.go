package dbmcp_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
	"github.com/lilabrooks/my-local-platform/db-mcp/internal/pilot"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSignedExecutorOutcomes(t *testing.T) {
	const account, role = "000000000001", "AROAFIXTUREREADER"
	const caller = "arn:aws:sts::" + account + ":assumed-role/fixture-reader/session"
	const host = "fixture.lambda-url.us-east-1.on.aws"
	const password = "fixture-outcome-credential"
	dir := t.TempDir()
	file := filepath.Join(dir, "empty")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", file)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", file)
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", "FIXTURE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-only-signing-material")
	t.Setenv("AWS_SESSION_TOKEN", "fixture-token")
	tools, err := dbmcp.LoadTools()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tools.Close)
	// The SQL double is keyed to this exact target. No physical database or
	// CA is used. Every invocation still goes through the real pilot executor.
	catalog, err := dbmcp.NewPilotReader("mysql", pilot.MySQL.Target(), "fixture.invalid", 3306, file, password)
	if err != nil {
		t.Fatal(err)
	}
	dbmcp.InstallSignedOutcomeFixture(t, tools, catalog.Targets[0])
	var routerLog, executorLog bytes.Buffer
	executor := pilot.Executor{Engine: pilot.MySQL, Tools: tools, Account: account, ReaderRole: role, Host: "fixture.invalid", Port: 3306,
		CAFile: file, Audit: dbmcp.NewAuditSink(&executorLog), Password: func(context.Context) (string, error) { return password, nil }}
	router, err := pilot.NewRouter(tools, pilot.MySQL, account, role, "AROAFIXTUREOBSERVER", executor.Handle, &routerLog)
	if err != nil {
		t.Fatal(err)
	}

	// Route the real signed bridge request directly into the router. The
	// fixture never dials the URL or supplies credentials from the host.
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != host || r.URL.Path != "/tools/run_sql" || r.Method != http.MethodPost ||
			!strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=FIXTURE/") {
			return nil, errors.New("expected a signed fixture request")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(body)
		if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) {
			return nil, errors.New("unexpected fixture payload hash")
		}
		identity := &events.LambdaFunctionURLRequestContextAuthorizerIAMDescription{AccountID: account, UserID: role + ":session", UserARN: caller}
		event := events.LambdaFunctionURLRequest{Version: "2.0", RawPath: r.URL.Path, Body: string(body),
			RequestContext: events.LambdaFunctionURLRequestContext{AccountID: account,
				Authorizer: &events.LambdaFunctionURLRequestContextAuthorizerDescription{IAM: identity},
				HTTP:       events.LambdaFunctionURLRequestContextHTTPDescription{Method: r.Method}}}
		response, err := router.Handle(r.Context(), event)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: response.StatusCode, Body: io.NopCloser(strings.NewReader(response.Body)), Header: make(http.Header)}, nil
	})
	server, err := pilot.Bridge(t.Context(), "https://"+host)
	if err != nil {
		t.Fatal(err)
	}
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "outcome-fixture", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	receipts := map[string]string{}
	var byteLimitedID string
	for _, tc := range []struct {
		outcome   string
		truncated bool
	}{
		{"unavailable", false}, {"ok", false}, {"denied", false}, {"invalid_query", false}, {"timeout", false},
		{"canceled", false}, {"busy", false}, {"refused", false}, {"ok", false}, {"ok", true},
	} {
		want := tc.outcome
		query := "SELECT station FROM readings WHERE state = ?"
		if want == "refused" {
			query = "SELECT station FROM excluded"
		}
		args := map[string]any{"target": pilot.MySQL.Target(), "database": "meter_demo", "sql": query, "params": []string{"fixture-bound-value"}}
		reply, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "run_sql", Arguments: args})
		if err != nil || len(reply.Content) != 1 || reply.IsError != (want != "ok") {
			t.Fatalf("%s: bad MCP result: %v", want, err)
		}
		data := reply.Content[0].(*mcp.TextContent).Text
		dbmcp.CheckOutcomeRedaction(t, data)
		var body struct {
			OK        bool
			Truncated bool
			Code      string
			RequestID string `json:"request_id"`
			Rows      json.RawMessage
		}
		if err := json.Unmarshal([]byte(data), &body); err != nil {
			t.Fatal(err)
		}
		if body.OK != (want == "ok") || len(body.RequestID) != 32 || receipts[body.RequestID] != "" {
			t.Fatal("missing or duplicated signed result")
		}
		if want == "ok" {
			wantRows := `[["fixture-control-value"]]`
			if tc.truncated {
				wantRows = "[]"
				byteLimitedID = body.RequestID
			}
			if string(body.Rows) != wantRows || body.Truncated != tc.truncated {
				t.Fatal("signed read returned unexpected rows or truncation")
			}
		} else if body.Code != want || body.Rows != nil {
			t.Fatalf("signed %s outcome: %s", want, data)
		}
		receipts[body.RequestID] = want
	}
	for _, log := range []*bytes.Buffer{&executorLog, &routerLog} {
		dbmcp.CheckOutcomeRedaction(t, log.String())
		if strings.Contains(log.String(), "fixture-control-value") {
			t.Fatal("a control row reached the signed audit")
		}
		seen := map[string]bool{}
		for line := range bytes.Lines(log.Bytes()) {
			var e struct {
				ID                                         string `json:"request_id"`
				RoleID                                     string `json:"role_id"`
				Caller, Operation, Outcome, Target, Object string
				Rows                                       *int
				Truncated                                  *bool
				Bytes                                      int
				Elapsed                                    int64 `json:"elapsed_ms"`
				Admitted                                   *bool `json:"db_admitted"`
			}
			dec := json.NewDecoder(bytes.NewReader(line))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&e); err != nil || e.Caller != caller || e.Operation != "run_sql" || e.Target != pilot.MySQL.Target() ||
				receipts[e.ID] != e.Outcome || e.Outcome == "" || seen[e.ID] || e.Outcome != "ok" && e.Rows != nil {
				t.Fatal("unmatched signed audit receipt")
			}
			if e.ID == byteLimitedID && log == &executorLog {
				if e.Truncated == nil || !*e.Truncated || e.Rows == nil || *e.Rows != 0 {
					t.Fatal("executor audit missed the row omitted during final byte fitting")
				}
			} else if e.Truncated != nil {
				t.Fatal("unexpected truncation field on a complete read, error or router receipt")
			}
			seen[e.ID] = true
		}
		if len(seen) != len(receipts) {
			t.Fatal("missing signed audit receipts")
		}
	}
	t.Logf("%d signed MCP replies matched both router and executor receipts", len(receipts))
}
