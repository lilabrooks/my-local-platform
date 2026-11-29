package dbmcp

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/alecthomas/participle/v2"
	"github.com/alecthomas/participle/v2/lexer"
)

// The grammar is the entire SQL interface. Driver statements are generated from
// this tree. No fragment of the caller's SQL is appended to a driver query.
var sqlLexer = lexer.MustSimple([]lexer.SimpleRule{
	{Name: "whitespace", Pattern: `\s+`},
	{Name: "Directive", Pattern: `/\*[!+]`}, // Vendor-executable comments and hints are outside the grammar.
	{Name: "comment", Pattern: `--[^\r\n]*|(?s:/\*.*?\*/)`},
	{Name: "Keyword", Pattern: `(?i:\b(?:SELECT|AS|FROM|WHERE|AND|OR|GROUP|BY|ORDER|ASC|DESC|NULLS|FIRST|LAST|LIMIT|TRUE|FALSE)\b)`},
	{Name: "Ident", Pattern: `[A-Za-z_][A-Za-z0-9_]*`},
	{Name: "Quoted", Pattern: "\"(?:[^\"]|\"\")*\"|\x60(?:[^\x60]|\x60\x60)*\x60"},
	{Name: "String", Pattern: `'(?:''|[^'])*'`},
	{Name: "Number", Pattern: `-?[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?`},
	{Name: "Op", Pattern: `<>|!=|<=|>=|[=<>]`},
	{Name: "Punct", Pattern: `[?*.,();]`},
})
var selectGrammar = participle.MustBuild[selectQuery](participle.Lexer(sqlLexer), participle.CaseInsensitive("Keyword", "Ident"), participle.UseLookahead(2))

type selectQuery struct {
	Columns   []selectItem `parser:"'SELECT' @@ (',' @@)*"`
	From      string       `parser:"'FROM' @(Ident|Quoted)"`
	Qualified string       `parser:"('.' @(Ident|Quoted))?"`
	Where     *disjunction `parser:"('WHERE' @@)?"`
	Group     []string     `parser:"('GROUP' 'BY' @(Ident|Quoted) (',' @(Ident|Quoted))*)?"`
	Order     []orderTerm  `parser:"('ORDER' 'BY' @@ (',' @@)*)?"`
	Limit     string       `parser:"('LIMIT' @Number)? ';'?"`
}
type selectItem struct {
	Star   bool   `parser:"( @'*'"`
	Count  bool   `parser:"| @'COUNT' '(' '*' ')'"`
	Column string `parser:"| @(Ident|Quoted) )"`
	Alias  string `parser:"('AS'? @(Ident|Quoted))?"`
}
type orderTerm struct {
	Field     string `parser:"@(Ident|Quoted)"`
	Direction string `parser:"@('ASC'|'DESC')?"`
	Nulls     string `parser:"('NULLS' @('FIRST'|'LAST'))?"`
}
type disjunction struct {
	Terms []*conjunction `parser:"@@ ('OR' @@)*"`
}
type conjunction struct {
	Terms []*predicate `parser:"@@ ('AND' @@)*"`
}
type predicate struct {
	Nested *disjunction `parser:"( '(' @@ ')' "`
	Field  string       `parser:"| @(Ident|Quoted)"`
	Op     string       `parser:"@Op"`
	Value  string       `parser:"@(String|Quoted|Number|'?'|'TRUE'|'FALSE') )"`
}

type statement struct {
	tag    string // Internal MySQL request attribution, added after compilation.
	text   string
	args   []any
	object string // Resolved catalog object for the audit record.
	// A zero-row projection on the same MySQL transaction supplies one type per predicate.
	mysqlTypeQuery string
	mysqlNumeric   []bool
}

const badSQL = refusal("Use a single catalog view, approved columns, comparisons, COUNT(*), grouping, ordering or LIMIT.")

type compiler struct {
	target        *Target
	fields        []string
	params, bound []any
	mysqlFields   []string
	mysqlNumeric  []bool
}

func (c *compiler) name(raw string) (string, error) {
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\x60') {
		if (raw[0] == '"') != (c.target.Engine == "postgres") {
			return "", badSQL
		}
		raw = raw[1 : len(raw)-1]
	} else if c.target.Engine == "postgres" {
		raw = strings.ToLower(raw)
	}
	if !identifier.MatchString(raw) {
		return "", badSQL
	}
	return raw, nil
}
func (c *compiler) quote(name string) string {
	if c.target.Engine == "postgres" {
		return "\"" + name + "\""
	}
	return "\x60" + name + "\x60"
}
func (c *compiler) field(raw string, allowed []string) (string, error) {
	name, err := c.name(raw)
	if err != nil {
		return "", badSQL
	}
	for _, candidate := range allowed {
		if name == candidate || c.target.Engine == "mysql" && strings.EqualFold(name, candidate) {
			return c.quote(candidate), nil
		}
	}
	return "", badSQL
}

// label compares quoted output names. MySQL column labels ignore case.
func (c *compiler) label(quoted string) string {
	if c.target.Engine == "mysql" {
		return strings.ToLower(quoted)
	}
	return quoted
}
func compileSQL(t *Target, source string, params []any, cap int) (statement, error) {
	if len(source) == 0 || len(source) > 8000 || len(params) > 100 || cap < 1 || cap > RowLimit {
		return statement{}, badSQL
	}
	// Bound recursion before the grammar descends through nested predicates.
	tokens, err := selectGrammar.Lex("", strings.NewReader(source))
	if err != nil {
		return statement{}, badSQL
	}
	depth := 0
	for _, tok := range tokens {
		switch tok.Value {
		case "(":
			depth++
		case ")":
			depth--
		}
		if depth < 0 || depth > 20 {
			return statement{}, badSQL
		}
	}
	q, err := selectGrammar.ParseString("", source)
	if err != nil {
		return statement{}, badSQL
	}
	c := compiler{target: t, params: params}
	object, err := c.name(q.From)
	if err != nil {
		return statement{}, err
	}
	if q.Qualified != "" {
		if object != t.Schema {
			return statement{}, badSQL
		}
		object, err = c.name(q.Qualified)
		if err != nil {
			return statement{}, err
		}
	}
	c.fields, err = t.fields(object)
	if err != nil {
		return statement{}, err
	}
	orderable := slices.Clone(c.fields)
	// Each output label maps to the selected expression it names. Repeating the
	// same expression under one label is unambiguous on both engines.
	const ambiguous = ""
	outputs := make(map[string]string)
	output := func(label, expr string) {
		key := c.label(label)
		if prev, seen := outputs[key]; seen && prev != expr {
			expr = ambiguous
		}
		outputs[key] = expr
	}
	var columns []string
	for _, item := range q.Columns {
		if item.Star {
			if item.Alias != "" {
				return statement{}, badSQL
			}
			for _, f := range c.fields {
				columns = append(columns, c.quote(f))
				output(c.quote(f), c.quote(f))
			}
			continue
		}
		expr := "COUNT(*)"
		if !item.Count {
			expr, err = c.field(item.Column, c.fields)
			if err != nil {
				return statement{}, err
			}
			if item.Alias == "" {
				output(expr, expr)
			}
		}
		if item.Alias != "" {
			alias, err := c.name(item.Alias)
			if err != nil {
				return statement{}, err
			}
			orderable = append(orderable, alias)
			output(c.quote(alias), expr)
			expr += " AS " + c.quote(alias)
		} else if item.Count && t.Engine == "postgres" {
			// PostgreSQL names this output count. Record it for ambiguity checks
			// without adding an implicit field to the catalog's ordering rules.
			output(c.quote("count"), expr)
		}
		columns = append(columns, expr)
	}
	from := " FROM " + c.quote(t.Schema) + "." + c.quote(object)
	query := "SELECT " + strings.Join(columns, ", ") + from
	if q.Where != nil {
		where, err := c.where(q.Where)
		if err != nil {
			return statement{}, err
		}
		query += " WHERE " + where
	}
	if len(c.params) != 0 {
		return statement{}, badSQL
	}
	if len(q.Group) > 0 {
		var group []string
		for _, raw := range q.Group {
			f, err := c.field(raw, c.fields)
			if err != nil {
				return statement{}, err
			}
			group = append(group, f)
		}
		query += " GROUP BY " + strings.Join(group, ", ")
	}
	if len(q.Order) > 0 {
		var order []string
		for _, term := range q.Order {
			f, err := c.field(term.Field, orderable)
			if err != nil {
				return statement{}, err
			}
			// PostgreSQL rejects a bare name shared by different selected
			// expressions. MySQL picks one, and can bind the null test below to
			// another, so refuse the name on both engines.
			named, isOutput := outputs[c.label(f)]
			if isOutput && named == ambiguous {
				return statement{}, badSQL
			}
			direction := "ASC"
			if strings.EqualFold(term.Direction, "DESC") {
				direction = "DESC"
			}
			if term.Nulls != "" {
				nulls := strings.ToUpper(term.Nulls)
				if t.Engine == "postgres" {
					direction += " NULLS " + nulls
				} else if (direction == "ASC") != (nulls == "FIRST") {
					// MySQL already sorts NULL first in ascending order and last in
					// descending order. Add the null test only to reverse that, so a
					// default placement can still read an index in order.
					// A bare ORDER BY name denotes the selected expression, while the
					// same name inside IS NULL can bind to a different input column.
					value := f
					if named == "COUNT(*)" {
						value = named
					} else if isOutput && c.label(named) != c.label(f) {
						value = c.quote(object) + "." + named
					}
					order = append(order, "("+value+" IS NULL) "+direction)
				}
			}
			order = append(order, f+" "+direction)
		}
		query += " ORDER BY " + strings.Join(order, ", ")
	}
	limit := uint64(cap) + 1
	if q.Limit != "" {
		n, err := strconv.ParseUint(q.Limit, 10, 64)
		if err != nil {
			return statement{}, badSQL
		}
		limit = min(limit, n)
	}
	stmt := statement{text: query + " LIMIT " + strconv.FormatUint(limit, 10), args: c.bound, object: object}
	if len(c.mysqlFields) > 0 {
		stmt.mysqlTypeQuery = "SELECT " + strings.Join(c.mysqlFields, ", ") + from + " LIMIT 0"
		stmt.mysqlNumeric = c.mysqlNumeric
	}
	return stmt, nil
}
func (c *compiler) where(expr *disjunction) (string, error) {
	var groups []string
	for _, group := range expr.Terms {
		var terms []string
		for _, p := range group.Terms {
			if p.Nested != nil {
				nested, err := c.where(p.Nested)
				if err != nil {
					return "", err
				}
				terms = append(terms, "("+nested+")")
				continue
			}
			f, err := c.field(p.Field, c.fields)
			if err != nil {
				return "", err
			}
			bind, err := c.bind(f, p.Value)
			if err != nil {
				return "", err
			}
			op := p.Op
			if op == "!=" {
				op = "<>"
			}
			terms = append(terms, f+" "+op+" "+bind)
		}
		groups = append(groups, strings.Join(terms, " AND "))
	}
	return strings.Join(groups, " OR "), nil
}

func (c *compiler) bind(field, token string) (string, error) {
	value, err := c.value(token)
	if err != nil {
		return "", err
	}
	bind := "?"
	if c.target.Engine == "postgres" {
		bind = "$" + strconv.Itoa(len(c.bound)+1)
	} else {
		// Preserve the caller's type before exact decimals become wire strings.
		// MySQL booleans are numeric (TRUE and FALSE are 1 and 0).
		_, isText := value.(string)
		c.mysqlFields = append(c.mysqlFields, field)
		c.mysqlNumeric = append(c.mysqlNumeric, !isText)
	}
	if n, numeric := value.(json.Number); numeric {
		if whole, err := n.Int64(); err == nil {
			value = whole
			if c.target.Engine == "postgres" {
				bind += "::bigint"
			}
		} else if c.target.Engine == "postgres" {
			// Bind text on the wire and let PostgreSQL parse the exact numeric.
			// Inferring the placeholder type from an integer column loses decimals.
			bind += "::text::numeric"
			value = n.String()
		} else {
			scale, err := mysqlDecimalScale(n.String())
			if err != nil {
				return "", err
			}
			bind = "CAST(? AS DECIMAL(65," + strconv.FormatInt(scale, 10) + "))"
			value = n.String()
		}
	}
	c.bound = append(c.bound, value)
	return bind, nil
}

// MySQL otherwise compares a string parameter and an integer as doubles.
// Choose the exact scale and refuse values DECIMAL(65,s) would round or clip.
func mysqlDecimalScale(number string) (int64, error) {
	const outOfRange = refusal("The number exceeds MySQL's exact decimal range.")
	significant, scale, err := decimalMagnitude(number)
	if err != nil {
		return 0, outOfRange
	}
	integerDigits := max(int64(len(significant))-scale, 0)
	scale = max(scale, 0)
	if scale > 30 || integerDigits+scale > 65 {
		return 0, outOfRange
	}
	return scale, nil
}

func (c *compiler) value(token string) (any, error) {
	switch {
	case token == "?":
		if len(c.params) == 0 {
			return nil, badSQL
		}
		v := c.params[0]
		c.params = c.params[1:]
		switch n := v.(type) {
		case nil:
			return nil, refusal("SQL comparisons require a non-null parameter.")
		case string, bool, json.Number:
			return n, nil
		case int64:
			return json.Number(strconv.FormatInt(n, 10)), nil
		case float64:
			return json.Number(strconv.FormatFloat(n, 'g', -1, 64)), nil
		default:
			return nil, badSQL
		}
	case strings.EqualFold(token, "true"), strings.EqualFold(token, "false"):
		return strings.EqualFold(token, "true"), nil
	case token[0] == '\'' || (token[0] == '"' && c.target.Engine == "mysql"):
		delim := token[:1]
		value := strings.ReplaceAll(token[1:len(token)-1], delim+delim, delim)
		// MySQL backslash escapes depend on sql_mode. Bound values are unambiguous.
		if c.target.Engine == "mysql" && strings.Contains(value, `\`) {
			return nil, refusal("Use a bound parameter for a MySQL string containing a backslash.")
		}
		return value, nil
	case token[0] == '-' || (token[0] >= '0' && token[0] <= '9'):
		return json.Number(token), nil
	default:
		return nil, badSQL
	}
}
