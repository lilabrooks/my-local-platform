package dbmcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestResultScalarFidelity(t *testing.T) {
	const marker = `{"unavailable_value":"non_scalar"}`
	const nonfinite = `{"unavailable_value":"non_finite"}`
	const badText = `{"unavailable_value":"invalid_text"}`
	for _, tc := range []struct {
		name string
		got  any
		want string
	}{
		{"SQL null", sqlScalar(nil, "FLOAT8"), "null"},
		{"SQL NaN", sqlScalar(math.NaN(), "FLOAT8"), nonfinite},
		{"Mongo infinity", mongoScalar(math.Inf(1)), nonfinite},
		{"Mongo null", mongoScalar(nil), "null"},
		{"literal marker", mongoScalar("[non-scalar]"), `"[non-scalar]"`},
		{"Mongo binary", mongoScalar(bson.Binary{Data: []byte{1, 2}}), marker},
		{"SQL binary", sqlScalar([]byte{1, 2}, "BYTEA"), marker},
		{"nested JSON masked", sqlScalar([]byte(`{"unavailable_value":"non_scalar"}`), "JSONB"), marker},
		{"Unicode replacement", sqlScalar("�", "TEXT"), `"�"`},
		{"SQL invalid bytes", sqlScalar([]byte{0xff}, "TEXT"), badText},
		{"SQL invalid JSON string bytes", sqlScalar([]byte{'"', 0xff, '"'}, "JSONB"), badText},
		{"Mongo invalid text double", mongoScalar(string([]byte{0xff})), badText},
		{"SQL decimal", sqlScalar([]byte("1.234567890123456789"), "DECIMAL"), `"1.234567890123456789"`},
		{"Mongo Decimal128 remains masked", mongoScalar(bson.NewDecimal128(0, 1)), marker},
		{"SQL exact integer", sqlScalar(int64(9007199254740993), "INT8"), "9007199254740993"},
		{"Mongo exact integer", mongoScalar(int64(9007199254740993)), "9007199254740993"},
		{"Postgres year one", sqlScalar(time.Time{}, "DATE"), `"0001-01-01"`},
	} {
		got, err := json.Marshal(tc.got)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: got %s (%v), want %s", tc.name, got, err, tc.want)
		}
	}
}

func TestResultPrefix(t *testing.T) {
	wide := strings.Repeat("x", ByteLimit+1)
	for _, tc := range []struct {
		name      string
		rows      []any
		count     int
		truncated bool
	}{
		{"empty", nil, 0, false},
		{"SQL wide first", []any{[]any{wide}, []any{"short"}}, 0, true},
		{"Mongo wide first", []any{document{"field": wide}, document{"field": "short"}}, 0, true},
		{"escaped field", []any{[]any{strings.Repeat("<", ByteLimit/5)}}, 0, true},
		{"smaller projection", []any{document{"sequence_no": 1}, document{"sequence_no": 2}}, 2, false},
	} {
		rows := newRowPrefix()
		for _, row := range tc.rows {
			rows.add(row)
		}
		body, count, err := fit(document{"ok": true, "request_id": "fixture", "rows": rows.rows, "truncated": rows.truncated}, RowLimit)
		var out struct {
			Rows      []any
			RowCount  int `json:"row_count"`
			Truncated bool
		}
		if err != nil || json.Unmarshal(body, &out) != nil || len(body) > ByteLimit || count != tc.count || out.RowCount != tc.count || len(out.Rows) != tc.count || out.Truncated != tc.truncated || bytes.Contains(body, []byte("short")) {
			t.Fatalf("%s: bytes=%d count=%d truncated=%v err=%v", tc.name, len(body), count, out.Truncated, err)
		}
	}
}

func TestWideCatalogOverStdio(t *testing.T) {
	fields := make([]string, 600)
	for i := range fields {
		fields[i] = fmt.Sprintf("field_%03d_%s", i, strings.Repeat("x", 53))
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	c := stdioWithCatalog(t, `[[targets]]
name="wide"
engine="postgres"
environment="local"
host="127.0.0.1"
port=58432
database="fixture"
username="fixture"
password_file="unused"
tls="local"
[targets.objects]
ordinary=["sequence_no"]
wide=`+string(encoded)+"\n")
	for _, table := range []string{"wide", "ordinary"} {
		result := c.call(t, "wide", "describe_table", document{"target": "wide", "database": "fixture", "table": table}, table == "ordinary")
		if table == "wide" {
			if result["message"] != "Response metadata exceeds the byte limit." {
				t.Fatal("wrong metadata refusal")
			}
		} else if len(result["fields"].([]any)) != 1 {
			t.Fatal("ordinary catalog recovery failed")
		}
	}
	c.checkAudit(t)
}
