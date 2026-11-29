package pilot

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Used by both the local signed rehearsal and the opt-in AWS verifier.
func fixtureRead(engine Engine) (tool, count, excluded string) {
	if engine == MongoDB {
		return "mongo_count",
			`{"target":"pilot-mongodb","database":"meter_demo","collection":"readings","filter":{"state":"ready"}}`,
			`{"target":"pilot-mongodb","database":"meter_demo","collection":"meter_events"}`
	}
	return "run_sql", strings.Replace(countArgs, "pilot-mysql", engine.Target(), 1),
		`{"target":"` + engine.Target() + `","database":"meter_demo","sql":"SELECT watts FROM meter_events"}`
}

func hasKnownCount(engine Engine, body map[string]any) bool {
	return hasFixtureCount(engine, body, 32)
}

func hasFixtureCount(engine Engine, body map[string]any, want int) bool {
	if engine == MongoDB {
		return body["count"] == float64(want)
	}
	rows, _ := json.Marshal(body["rows"])
	return string(rows) == fmt.Sprintf("[[%d]]", want)
}

func TestPilotEngineSelection(t *testing.T) {
	for _, tc := range []struct {
		input  string
		engine Engine
		port   int
		tool   string
	}{
		{"", MySQL, 3306, "run_sql"}, {"mysql", MySQL, 3306, "run_sql"},
		{"postgres", Postgres, 5432, "run_sql"}, {"mongodb", MongoDB, 27017, "mongo_count"},
	} {
		engine, err := ParseEngine(tc.input)
		tool, count, excluded := fixtureRead(engine)
		if err != nil || engine != tc.engine || engine.Port() != tc.port || tool != tc.tool ||
			!json.Valid([]byte(count)) || !json.Valid([]byte(excluded)) || !strings.Contains(count, engine.Target()) {
			t.Fatal("invalid deployment or verifier selection for", tc.input)
		}
	}
	if _, err := ParseEngine("other"); err == nil {
		t.Fatal("accepted an unknown engine")
	}
	for _, name := range []string{"", "other"} {
		if _, err := explicitEngine(name); err == nil {
			t.Fatalf("live verifier accepted %q as its engine", name)
		}
	}
}

func TestPilotVerifierRequiresTheEngineCountShape(t *testing.T) {
	sql := map[string]any{"rows": [][]int{{32}}}
	mongo := map[string]any{"count": float64(32)}
	for _, engine := range []Engine{MySQL, Postgres} {
		if !hasKnownCount(engine, sql) || hasKnownCount(engine, mongo) {
			t.Fatal("SQL needs a single row containing 32")
		}
	}
	if !hasKnownCount(MongoDB, mongo) || hasKnownCount(MongoDB, sql) ||
		hasKnownCount(MongoDB, map[string]any{"count": "32"}) {
		t.Fatal("MongoDB needs a numeric count of 32")
	}
}
