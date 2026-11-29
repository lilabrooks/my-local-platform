package pilot

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

type fixtureSample struct {
	label  string
	where  string
	filter map[string]any
	want   int
}

// The ready count is checked separately for both profiles, including the denied observer call.
func datasetSamples(profile string) ([]fixtureSample, error) {
	switch profile {
	case "canonical":
		return []fixtureSample{{"total", "", nil, 64}}, nil
	case "expanded":
		station := fixtureSample{"scale-07", " WHERE station='scale-07'", map[string]any{"station": "scale-07"}, 8192}
		point := fixtureSample{"sequence 81", " WHERE sequence_no=81", map[string]any{"sequence_no": 81}, 1}
		first := []fixtureSample{
			{"total", "", nil, 131136},
			{"appended", " WHERE state='scale'", map[string]any{"state": "scale"}, 131072},
			station, point,
		}
		station.label += " repeat"
		point.label += " repeat"
		return append(first, station, point), nil
	default:
		return nil, fmt.Errorf("select the canonical or expanded dataset explicitly")
	}
}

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

func TestDatasetProfile(t *testing.T) {
	for _, invalid := range []string{"", "scale", "other"} {
		if _, err := datasetSamples(invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	for profile, total := range map[string]int{"canonical": 64, "expanded": 131136} {
		samples, err := datasetSamples(profile)
		if err != nil || len(samples) == 0 || samples[0].want != total {
			t.Fatalf("incorrect total for %s", profile)
		}
		for _, engine := range []Engine{MySQL, Postgres, MongoDB} {
			for _, candidateCount := range []int{64, 131136} {
				body := map[string]any{"rows": [][]int{{candidateCount}}}
				if engine == MongoDB {
					body = map[string]any{"count": float64(candidateCount)}
				}
				if hasFixtureCount(engine, body, samples[0].want) != (candidateCount == total) {
					t.Fatalf("%s/%s accepted the wrong population", engine, profile)
				}
			}
		}
	}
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
