package database

import (
	"image"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"

	"flint/nativeui/database/db"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/syntax"
)

// Completion in a SQL console (lib/sqlDialects.ts on @codemirror/lang-sql):
// the dialect's keywords and types, and the database's schema: schemas and
// the default schema's tables bare, a schema's tables after "schema.", a
// table's columns after "table." or "schema.table.".

// ClickHouse's words (sqlDialects.ts).
var (
	clickhouseKeywords = strings.Fields(`select from where and or not in is null like ilike between as on join inner left right full outer cross
array any all asof semi anti using group by order having limit offset with totals rollup cube union
except intersect distinct case when then else end insert into values create table view materialized
database dictionary if exists drop alter add modify column rename truncate optimize final settings
format engine partition primary key sample prewhere global local interval desc asc nulls first last
show tables databases describe explain system kill query mutation delete update ttl codec default
alias materialized ephemeral comment to attach detach replace temporary live window over rows range
unbounded preceding following current row qualify grouping sets`)
	clickhouseTypes = strings.Fields(`uint8 uint16 uint32 uint64 uint128 uint256 int8 int16 int32 int64 int128 int256 float32 float64
decimal decimal32 decimal64 decimal128 decimal256 bool boolean string fixedstring uuid date date32
datetime datetime64 enum enum8 enum16 lowcardinality array tuple map nullable ipv4 ipv6 json object
nested aggregatefunction simpleaggregatefunction nothing`)
	clickhouseBuiltins = strings.Fields(`count sum avg min max uniq uniqexact uniqcombined quantile quantiles quantileexact argmin argmax
grouparray groupuniqarray topk any anylast if multiif coalesce ifnull nullif tostring touint64 toint64
tofloat64 todate todatetime todatetime64 tostartofday tostartofhour tostartofminute tostartofweek
tostartofmonth tostartofinterval now today yesterday formatdatetime parsedatetimebesteffort
arrayjoin arraymap arrayfilter arraycount length has hasany hasall empty notempty splitbychar
concat substring lower upper trim replaceall match extract jsonextract jsonextractstring
jsonextractint visitparamextractstring cityhash64 siphash64 rand round floor ceil abs`)
)

// defaultSchema resolves unqualified table names (sqlDialects.ts).
func defaultSchema(driver, database string) string {
	if driver == string(db.Postgres) {
		return "public"
	}
	if database == "" {
		return "default"
	}
	return database
}

func isIdent(r byte) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 0x80
}

// identBefore returns the word before col in line and where it starts.
func identBefore(line string, col int) (string, int) {
	i := col
	for i > 0 && isIdent(line[i-1]) {
		i--
	}
	return line[i:col], i
}

// Completions are the items for the text before the cursor (pure, for tests):
// from is the column where the replaced word starts.
func Completions(driver, database string, tables []db.Table, line string, col int) (from int, items []editor.CompletionItem) {
	word, from := identBefore(line, col)
	_ = word
	// A qualifier: "a." or "a.b." before the word.
	var quals []string
	at := from
	for at > 0 && line[at-1] == '.' {
		q, start := identBefore(line, at-1)
		if q == "" {
			break
		}
		quals = append([]string{strings.Trim(q, `"`+"`")}, quals...)
		at = start
	}
	def := defaultSchema(driver, database)
	switch len(quals) {
	case 0:
		seen := map[string]bool{}
		for _, t := range tables {
			if !seen["s:"+t.Schema] {
				seen["s:"+t.Schema] = true
				items = append(items, editor.CompletionItem{Label: t.Schema, Type: "namespace"})
			}
			if t.Schema == def {
				items = append(items, editor.CompletionItem{Label: t.Name, Type: "class", Detail: t.Kind})
			}
		}
		kw, types := syntax.SQLWords()
		var builtins []string
		if driver == string(db.ClickHouse) {
			kw, types, builtins = clickhouseKeywords, clickhouseTypes, clickhouseBuiltins
		}
		for _, k := range kw {
			items = append(items, editor.CompletionItem{Label: k, Type: "keyword"})
		}
		for _, k := range types {
			items = append(items, editor.CompletionItem{Label: k, Type: "type"})
		}
		for _, k := range builtins {
			items = append(items, editor.CompletionItem{Label: k, Type: "function"})
		}
	case 1:
		q := quals[0]
		for _, t := range tables {
			if t.Schema == q {
				items = append(items, editor.CompletionItem{Label: t.Name, Type: "class", Detail: t.Kind})
			}
		}
		for _, t := range tables {
			if t.Name == q && t.Schema == def {
				for _, c := range t.Columns {
					items = append(items, editor.CompletionItem{Label: c.Name, Type: "property", Detail: c.Type})
				}
			}
		}
	default:
		s, n := quals[len(quals)-2], quals[len(quals)-1]
		for _, t := range tables {
			if t.Schema == s && t.Name == n {
				for _, c := range t.Columns {
					items = append(items, editor.CompletionItem{Label: c.Name, Type: "property", Detail: c.Type})
				}
			}
		}
	}
	return from, items
}

// complete is the editor's completion hook.
func (c *console) complete(p buffer.Pos, explicit bool) {
	conn, ok := c.conn()
	driver, database := string(db.Postgres), ""
	var tables []db.Table
	if ok {
		driver = string(conn.Driver)
		database = c.sc.Database
		if database == "" {
			database = c.fallback(conn)
		}
		if e := c.a.schemas[schemaKey(conn.ID, ResolveDatabase(conn, c.sc.Database))]; e != nil {
			tables = e.tables
		}
	}
	line := c.ed.Doc().Buffer().Line(p.Line)
	from, items := Completions(driver, database, tables, line, min(p.Col, len(line)))
	word := line[from:min(p.Col, len(line))]
	if !explicit && word == "" && (from == 0 || line[from-1] != '.') {
		return
	}
	c.ed.ShowCompletions(buffer.Pos{Line: p.Line, Col: from}, items, false)
}

// hoverTip shows a tooltip while the pointer is over a size-box at the
// current origin.
func hoverTip(gtx C, a *Area, tag *int, size image.Point, text string) {
	h := a.hover(tag)
	if h.Update(gtx.Source) {
		a.s.Tooltip(text)
	}
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	h.Add(gtx.Ops)
}

func (a *Area) hover(tag *int) *gesture.Hover {
	if a.hovers == nil {
		a.hovers = map[*int]*gesture.Hover{}
	}
	h := a.hovers[tag]
	if h == nil {
		h = &gesture.Hover{}
		a.hovers[tag] = h
	}
	return h
}
