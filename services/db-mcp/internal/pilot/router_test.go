package pilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testAccount = "000000000001"
const testReader = "AROAFIXTUREREADER"
const testObserver = "AROAFIXTUREOBSERVER"
const countArgs = `{"target":"pilot-mysql","database":"meter_demo","sql":"SELECT COUNT(*) AS total FROM readings WHERE state = ?","params":["ready"]}`

func urlEvent(role, name, body string) events.LambdaFunctionURLRequest {
	auth := &events.LambdaFunctionURLRequestContextAuthorizerIAMDescription{AccountID: testAccount, UserID: role + ":session",
		UserARN: "arn:aws:sts::" + testAccount + ":assumed-role/" + role + "/session"}
	return events.LambdaFunctionURLRequest{Version: "2.0", RawPath: toolPath + name, Body: body,
		RequestContext: events.LambdaFunctionURLRequestContext{AccountID: testAccount,
			Authorizer: &events.LambdaFunctionURLRequestContextAuthorizerDescription{IAM: auth},
			HTTP:       events.LambdaFunctionURLRequestContextHTTPDescription{Method: "POST"}}}
}

func newTools(t *testing.T) *dbmcp.Tools {
	t.Helper()
	tools, err := dbmcp.LoadTools()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tools.Close)
	return tools
}

func TestRoleBoundary(t *testing.T) {
	var log bytes.Buffer
	tools := newTools(t)
	r, err := NewRouter(tools, MySQL, testAccount, testReader, testObserver, nil, &log)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*events.LambdaFunctionURLRequest)
		status int
		code   string
	}{
		{"identity absent", func(e *events.LambdaFunctionURLRequest) { e.RequestContext.Authorizer = nil }, 403, "denied"},
		{"different account", func(e *events.LambdaFunctionURLRequest) { e.RequestContext.Authorizer.IAM.AccountID = "000000000002" }, 403, "denied"},
		{"different ARN account", func(e *events.LambdaFunctionURLRequest) {
			e.RequestContext.Authorizer.IAM.UserARN = "arn:aws:sts::000000000002:assumed-role/test/session"
		}, 403, "denied"},
		{"different session", func(e *events.LambdaFunctionURLRequest) {
			e.RequestContext.Authorizer.IAM.UserID = testReader + ":another"
		}, 403, "denied"},
		{"replaced role", func(e *events.LambdaFunctionURLRequest) {
			e.RequestContext.Authorizer.IAM.UserID = "AROAREPLACEMENT:session"
		}, 403, "denied"},
		{"ambiguous target", func(e *events.LambdaFunctionURLRequest) {
			e.Body = `{"target":"pilot-mysql","target":"other"}`
			e.RawPath = toolPath + "list_databases"
		}, 200, "refused"},
		{"unconfigured executor", func(*events.LambdaFunctionURLRequest) {}, 200, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := urlEvent(testReader, "run_sql", countArgs)
			tc.change(&e)
			resp, err := r.Handle(t.Context(), e)
			var body struct{ Code string }
			if err != nil || json.Unmarshal([]byte(resp.Body), &body) != nil || resp.StatusCode != tc.status || body.Code != tc.code {
				t.Fatalf("%d %s %v", resp.StatusCode, body.Code, err)
			}
		})
	}
	var called int
	r.invoke = func(_ context.Context, c Invocation) (json.RawMessage, error) {
		called++
		return success("wrong-id", map[string]any{}), nil
	}
	out, err := r.Handle(t.Context(), urlEvent(testReader, "run_sql", countArgs))
	if err != nil || called != 1 || !strings.Contains(out.Body, `"code":"unavailable"`) {
		t.Fatal("mismatched executor response was accepted")
	}
	if strings.Contains(log.String(), "SELECT") || strings.Contains(log.String(), `"ready"`) {
		t.Fatal("query content reached audit")
	}
}

// This test transport verifies the actual Go signer's request at a local TLS
// endpoint using two fixture credentials, then supplies the corresponding URL
// event. Only AWS can establish its live IAM and function invocation behavior.
func fixtureKey(role string) aws.Credentials {
	return aws.Credentials{AccessKeyID: role, SecretAccessKey: "fixture-only-signing-material", SessionToken: "fixture-token"}
}

func signedHandler(router *Router) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		date, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
		if err != nil {
			http.Error(w, "bad date", http.StatusForbidden)
			return
		}
		hash := sha256.Sum256(b)
		sum := hex.EncodeToString(hash[:])
		for _, role := range []string{testReader, testObserver} {
			key := fixtureKey(role)
			candidate, _ := http.NewRequestWithContext(r.Context(), r.Method, "https://"+r.Host+r.URL.RequestURI(), bytes.NewReader(b))
			candidate.Header.Set("Content-Type", "application/json")
			candidate.Header.Set("X-Amz-Content-Sha256", sum)
			err := v4.NewSigner().SignHTTP(r.Context(), key, candidate, sum, "lambda", "us-east-1", date)
			if err != nil || candidate.Header.Get("Authorization") != r.Header.Get("Authorization") || sum != r.Header.Get("X-Amz-Content-Sha256") || r.Header.Get("X-Amz-Security-Token") != key.SessionToken {
				continue
			}
			e := urlEvent(role, strings.TrimPrefix(r.URL.Path, toolPath), string(b))
			// Both callers claim the reader label in an untrusted header.
			e.Headers = map[string]string{"x-caller": testReader}
			resp, err := router.Handle(r.Context(), e)
			if err != nil {
				http.Error(w, "router error", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.WriteString(w, resp.Body)
			return
		}
		http.Error(w, "signature rejected", http.StatusForbidden)
	})
}

func signedHarness(t *testing.T, router *Router) func(string) *mcp.ClientSession {
	t.Helper()
	server := httptest.NewTLSServer(signedHandler(router))
	t.Cleanup(server.Close)
	return func(role string) *mcp.ClientSession {
		k := fixtureKey(role)
		client := signedClient{server.URL, "us-east-1", credentials.NewStaticCredentialsProvider(k.AccessKeyID, k.SecretAccessKey, k.SessionToken), server.Client(), v4.NewSigner()}
		s := router.tools.Server(client.call)
		a, b := mcp.NewInMemoryTransports()
		ss, err := s.Connect(t.Context(), a, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ss.Close() })
		c := mcp.NewClient(&mcp.Implementation{Name: "pilot-test", Version: "1"}, nil)
		cs, err := c.Connect(t.Context(), b, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}
}

func toolCall(t *testing.T, client *mcp.ClientSession, name, args, outcome string) map[string]any {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)})
	if err != nil || len(result.Content) != 1 {
		t.Fatalf("%s: bad protocol result: %v", name, err)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: expected text content", name)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(content.Text), &body); err != nil {
		t.Fatal(err)
	}
	if result.IsError != (outcome != "ok") || body["ok"] != (outcome == "ok") || outcome != "ok" && body["code"] != outcome {
		t.Fatalf("%s: isError=%t, ok=%v, code=%v, want %s", name, result.IsError, body["ok"], body["code"], outcome)
	}
	if id, _ := body["request_id"].(string); !requestIDPattern.MatchString(id) {
		t.Fatal("missing request ID")
	}
	return body
}

func TestSignedAdvertisedToolAuthorization(t *testing.T) {
	var dispatches atomic.Int32
	invoke := func(_ context.Context, call Invocation) (json.RawMessage, error) {
		dispatches.Add(1)
		return success(call.RequestID, map[string]any{"routed_tool": call.Tool, "routed_role": call.RoleID}), nil
	}
	r, err := NewRouter(newTools(t), MySQL, testAccount, testReader, testObserver, invoke, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	client := signedHarness(t, r)
	reader, observer := client(testReader), client(testObserver)
	const collection = `{"target":"pilot-mysql","database":"meter_demo","collection":"readings"}`
	cases := map[string]string{
		"whoami":          "{}",
		"list_targets":    "{}",
		"list_databases":  `{"target":"pilot-mysql"}`,
		"list_tables":     `{"target":"pilot-mysql","database":"meter_demo"}`,
		"describe_table":  `{"target":"pilot-mysql","database":"meter_demo","table":"readings"}`,
		"run_sql":         countArgs,
		"explain_query":   countArgs,
		"mongo_find":      collection,
		"mongo_count":     collection,
		"mongo_distinct":  `{"target":"pilot-mysql","database":"meter_demo","collection":"readings","field":"watts"}`,
		"mongo_aggregate": `{"target":"pilot-mysql","database":"meter_demo","collection":"readings","pipeline":[]}`,
	}
	// A caller can name a tool directly. Use the reader's full advertised inventory
	// to exercise the observer's access to every tool, including discovery.
	for tool, err := range reader.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		name := tool.Name
		args, ok := cases[name]
		if !ok {
			t.Errorf("advertised tool %q has no authorization case", name)
			continue
		}
		delete(cases, name)
		t.Run(name, func(t *testing.T) {
			before := dispatches.Load()
			switch name {
			case "whoami":
				for role, session := range map[string]*mcp.ClientSession{testObserver: observer, testReader: reader} {
					me := toolCall(t, session, name, args, "ok")
					want := "arn:aws:sts::" + testAccount + ":assumed-role/" + role + "/session"
					if me["transport"] != "aws-iam" || me["user"] != want {
						t.Fatalf("unexpected identity for %s: %v", role, me)
					}
				}
			case "list_targets":
				empty := toolCall(t, observer, name, args, "ok")["targets"]
				allowed := toolCall(t, reader, name, args, "ok")["targets"]
				want := []any{map[string]any{"target": MySQL.Target(), "engine": "mysql", "environment": "test"}}
				if !reflect.DeepEqual(empty, []any{}) || !reflect.DeepEqual(allowed, want) {
					t.Fatalf("unexpected targets: observer=%v reader=%v", empty, allowed)
				}
			default:
				denied := toolCall(t, observer, name, args, "denied")
				if len(denied) != 4 || denied["message"] != "Target unavailable to this caller." {
					t.Fatalf("expected a generic target denial, got %v", denied)
				}
				if dispatches.Load() != before {
					t.Fatal("observer call reached the executor")
				}
				routed := toolCall(t, reader, name, args, "ok")
				if dispatches.Load() != before+1 || routed["routed_tool"] != name || routed["routed_role"] != testReader {
					t.Fatalf("reader call did not reach the executor once as %s: %v", name, routed)
				}
				return
			}
			if dispatches.Load() != before {
				t.Fatal("discovery reached the executor")
			}
		})
	}
	for name := range cases {
		t.Errorf("authorization case %q was not advertised", name)
	}
}

func TestSignedReaderReceivesBusy(t *testing.T) {
	var log bytes.Buffer
	r, err := NewRouter(newTools(t), MySQL, testAccount, testReader, testObserver, func(_ context.Context, c Invocation) (json.RawMessage, error) {
		return failure(c.RequestID, "busy", "The database reader is at capacity. Retry later."), nil
	}, &log)
	if err != nil {
		t.Fatal(err)
	}
	result := toolCall(t, signedHarness(t, r)(testReader), "run_sql", countArgs, "busy")
	var audit auditEvent
	if err := json.Unmarshal(log.Bytes(), &audit); err != nil || audit.Outcome != "busy" || audit.RequestID != result["request_id"] {
		t.Fatal("signed busy receipt mismatch", err)
	}
}

func TestExecutorRejectsBeforeSecret(t *testing.T) {
	accessed := false
	e := Executor{Engine: MySQL, Tools: newTools(t), Account: testAccount, ReaderRole: testReader, Password: func(context.Context) (string, error) { accessed = true; return "", errors.New("unused") }}
	request := Invocation{strings.Repeat("0", 32), "arn:aws:sts::" + testAccount + ":assumed-role/test/session", testObserver, "run_sql", json.RawMessage(countArgs)}
	if _, err := e.Handle(t.Context(), request); err == nil {
		t.Fatal("observer reached the reader")
	}
	request.RoleID = testReader
	request.Arguments = json.RawMessage(strings.ReplaceAll(countArgs, MySQL.Target(), "unknown"))
	if _, err := e.Handle(t.Context(), request); err == nil || accessed {
		t.Fatal("invalid target reached secret retrieval")
	}
	// Keep the approved query and target valid while exceeding the byte cap.
	padded := countArgs[:len(countArgs)-1] + strings.Repeat(" ", dbmcp.ArgumentLimit+1-len(countArgs)) + "}"
	request.Arguments = json.RawMessage(padded)
	if _, err := e.Handle(t.Context(), request); err == nil || accessed {
		t.Fatal("oversized arguments reached secret retrieval")
	}
}
