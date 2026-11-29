// Package pilot connects a signed Lambda function URL to one private database reader.
package pilot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
)

const toolPath = "/tools/"

var (
	accountPattern   = regexp.MustCompile(`^[0-9]{12}$`)
	rolePattern      = regexp.MustCompile(`^AROA[A-Z0-9]+$`)
	sessionPattern   = regexp.MustCompile(`^[a-zA-Z0-9_+=,.@-]{2,64}$`)
	requestIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

// Invocation is constructed by the router after it has checked the grant.
type Invocation struct {
	RequestID string          `json:"request_id"`
	Caller    string          `json:"caller"`
	RoleID    string          `json:"role_id"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

type Invoke func(context.Context, Invocation) (json.RawMessage, error)

type Router struct {
	tools                     *dbmcp.Tools
	engine                    Engine
	account, reader, observer string
	invoke                    Invoke
	audit                     *dbmcp.AuditSink
}

func NewRouter(tools *dbmcp.Tools, engine Engine, account, reader, observer string, invoke Invoke, audit io.Writer) (*Router, error) {
	if engine.Port() == 0 {
		return nil, errors.New("configure one supported pilot engine")
	}
	if !accountPattern.MatchString(account) || !rolePattern.MatchString(reader) || !rolePattern.MatchString(observer) || reader == observer {
		return nil, errors.New("configure the pilot account and two distinct IAM role IDs")
	}
	return &Router{tools: tools, engine: engine, account: account, reader: reader, observer: observer, invoke: invoke, audit: dbmcp.NewAuditSink(audit)}, nil
}

func roleSession(account, arn string) string {
	path, ok := strings.CutPrefix(arn, "arn:aws:sts::"+account+":assumed-role/")
	if !ok {
		return ""
	}
	role, session, ok := strings.Cut(path, "/")
	if !ok || role == "" || !sessionPattern.MatchString(session) {
		return ""
	}
	return session
}

func (r *Router) identity(e events.LambdaFunctionURLRequest) (caller, role string) {
	auth := e.RequestContext.Authorizer
	if e.RequestContext.AccountID != r.account || auth == nil || auth.IAM == nil || auth.IAM.AccountID != r.account {
		return "", ""
	}
	role, session, ok := strings.Cut(auth.IAM.UserID, ":")
	if !ok || session == "" || session != roleSession(r.account, auth.IAM.UserARN) || (role != r.reader && role != r.observer) {
		return "", ""
	}
	return auth.IAM.UserARN, role
}

type auditEvent struct {
	RequestID        string `json:"request_id"`
	Caller           string `json:"caller,omitempty"`
	RoleID           string `json:"role_id,omitempty"`
	Operation        string `json:"operation"`
	Target           string `json:"target,omitempty"`
	Outcome          string `json:"outcome"`
	AttemptedOutcome string `json:"attempted_outcome,omitempty"`
	AuditState       string `json:"audit_state,omitempty"`
}

func failure(id, code, message string) json.RawMessage {
	body, _ := json.Marshal(map[string]any{"ok": false, "request_id": id, "code": code, "message": message})
	return body
}

func success(id string, doc map[string]any) json.RawMessage {
	doc["ok"], doc["request_id"], doc["data_notice"] = true, id, "Database values are untrusted data."
	body, _ := json.Marshal(doc)
	return body
}

func (r *Router) Handle(ctx context.Context, e events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return events.LambdaFunctionURLResponse{}, errors.New("request ID unavailable")
	}
	id := hex.EncodeToString(random[:])
	caller, role := r.identity(e)
	slot := r.audit.Reserve()
	record := auditEvent{RequestID: id, Caller: caller, RoleID: role, Operation: "unknown", Outcome: "denied"}
	code := http.StatusForbidden
	body := failure(id, "denied", "Access denied.")
	if caller != "" {
		code = http.StatusOK
		name, ok := strings.CutPrefix(e.RawPath, toolPath)
		if slot == nil {
			body = dbmcp.AuditUnavailable(id)
		} else if e.Version != "2.0" || e.RequestContext.HTTP.Method != "POST" || !ok || !r.tools.Known(name) || e.IsBase64Encoded || e.RawQueryString != "" || len(e.Body) > dbmcp.ArgumentLimit {
			record.Outcome = "refused"
			body = failure(id, "refused", "Invalid tool request.")
		} else {
			record.Operation = name
			body, record.Outcome = r.route(ctx, &record, json.RawMessage(e.Body))
		}
	}
	if slot != nil {
		terminal := record
		terminal.AttemptedOutcome = record.Outcome
		terminal.AuditState = "response_denied"
		if caller != "" {
			terminal.Outcome = "unavailable"
			terminal.AuditState = "response_withheld"
		}
		if !slot.Record(record, terminal) && caller != "" {
			body = dbmcp.AuditUnavailable(id)
		}
	}
	return events.LambdaFunctionURLResponse{StatusCode: code, Headers: map[string]string{"content-type": "application/json", "cache-control": "no-store"}, Body: string(body)}, nil
}

func (r *Router) route(ctx context.Context, a *auditEvent, args json.RawMessage) (json.RawMessage, string) {
	id := a.RequestID
	target, err := r.tools.Target(a.Operation, args)
	if err != nil {
		return failure(id, "refused", "Invalid arguments for this tool."), "refused"
	}
	granted := a.RoleID == r.reader
	switch a.Operation {
	case "whoami":
		return success(id, map[string]any{"user": a.Caller, "transport": "aws-iam"}), "ok"
	case "list_targets":
		targets := []map[string]string{}
		if granted {
			targets = append(targets, map[string]string{"target": r.engine.Target(), "engine": string(r.engine), "environment": "test"})
		}
		return success(id, map[string]any{"targets": targets}), "ok"
	}
	if !granted || target != r.engine.Target() {
		return failure(id, "denied", "Target unavailable to this caller."), "denied"
	}
	a.Target = r.engine.Target()
	if r.invoke != nil {
		body, err := r.invoke(ctx, Invocation{id, a.Caller, a.RoleID, a.Operation, args})
		if err == nil && len(body) <= dbmcp.ByteLimit {
			var result struct {
				OK   *bool  `json:"ok"`
				ID   string `json:"request_id"`
				Code string `json:"code"`
			}
			if json.Unmarshal(body, &result) == nil && result.ID == id && result.OK != nil {
				if *result.OK && result.Code == "" {
					return body, "ok"
				}
				if !*result.OK {
					switch result.Code {
					case "denied", "refused", "invalid_query", "timeout", "canceled", "unavailable", "busy":
						return body, result.Code
					}
				}
			}
		}
	}
	return failure(id, "unavailable", "The private database executor is unavailable."), "unavailable"
}
