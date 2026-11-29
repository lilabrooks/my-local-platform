package dbmcp

import (
	"encoding/json"
	"unicode/utf8"
)

// Every returned database field is a scalar. A fixed object can therefore
// describe a withheld value without colliding with a literal string or null.
type valueMarker struct {
	Reason string `json:"unavailable_value"`
}

var nonScalar = valueMarker{"non_scalar"}

func textScalar(s string) any {
	if !utf8.ValidString(s) {
		return valueMarker{"invalid_text"}
	}
	return s
}

// Keep only a prefix capable of fitting the logical response. The lower bound
// counts text bytes before JSON escaping and at least one byte per value. fit
// applies the exact encoded limit, including response metadata.
type rowPrefix struct {
	rows      []any
	remaining int
	truncated bool
}

func newRowPrefix() rowPrefix {
	return rowPrefix{rows: []any{}, remaining: ByteLimit}
}

func (p *rowPrefix) add(row any) {
	if p.truncated || len(p.rows) == RowLimit || exceedsJSONBudget(row, &p.remaining) {
		p.truncated = true
		return
	}
	p.rows = append(p.rows, row)
}

func exceedsJSONBudget(value any, remaining *int) bool {
	(*remaining)--
	if *remaining < 0 {
		return true
	}
	switch v := value.(type) {
	case string:
		*remaining -= len(v)
	case json.Number:
		*remaining -= len(v) - 1
	case []any:
		for _, item := range v {
			if exceedsJSONBudget(item, remaining) {
				return true
			}
		}
	case document:
		for k, item := range v {
			*remaining -= len(k)
			if exceedsJSONBudget(item, remaining) {
				return true
			}
		}
	case []string:
		for _, s := range v {
			if exceedsJSONBudget(s, remaining) {
				return true
			}
		}
	case []document:
		for _, d := range v {
			if exceedsJSONBudget(d, remaining) {
				return true
			}
		}
	}
	return *remaining < 0
}
