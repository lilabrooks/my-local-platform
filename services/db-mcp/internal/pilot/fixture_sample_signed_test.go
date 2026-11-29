//go:build integration || awspilot

package pilot

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s fixtureSample) read(t *testing.T, engine Engine, reader *mcp.ClientSession, tool string) string {
	t.Helper()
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
	start := time.Now()
	result := toolCall(t, reader, tool, string(payload), "ok")
	elapsed := time.Since(start)
	if !hasFixtureCount(engine, result, s.want) {
		t.Fatalf("%s: expected count %d", s.label, s.want)
	}
	id := result["request_id"].(string)
	t.Logf("signed %s count = %d, request_id=%s client_elapsed=%s", s.label, s.want, id, elapsed)
	return id
}
