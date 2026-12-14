package database

import (
	"image"
	"image/color"
	"strconv"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

type (
	// C is Gio's layout context.
	C = layout.Context
	// D is Gio's layout dimensions.
	D = layout.Dimensions
)

// The Databases panel (sidebar/DatabasePanel.tsx, DatabaseTree.tsx): the
// connections, each expanding into "Databases (N)", each database into its
// schema tree (Postgres: schemas, tables, columns; ClickHouse: tables,
// columns).

type rowKind uint8

const (
	rowConn rowKind = iota
	rowDatabases
	rowMessage
	rowDatabase
	rowSchema
	rowTable
	rowColumn
)

// row is a line of the tree.
type row struct {
	kind  rowKind
	key   string
	depth int
	conn  db.Connection
	info  db.DatabaseInfo
	// scratchDB is the database a console opened here gets ("" = the
	// profile's default).
	scratchDB string
	text      string // a message, the "Databases (N)" label, a schema name
	errMsg    bool   // the message is an error
	count     int    // a schema's tables
	table     db.Table
	column    db.Column
	open      bool
	refresh   func() // the table's database refresh
}

type rowState struct {
	click   gesture.Click
	hover   gesture.Hover
	hovered bool
	menu    int // the right-click tag
	acts    [4]gesture.Click
}

type panel struct {
	a    *Area
	list widget.List
	rows map[string]*rowState

	connOpen  map[string]bool
	dbsClosed map[string]bool
	open      map[string]bool // database, schema and table rows by key, when set
	requested map[string]bool // schema loads asked for by an open database row

	add      controls.IconButton
	addEmpty controls.Button
}

func newPanel(a *Area) *panel {
	p := &panel{a: a, rows: map[string]*rowState{}, connOpen: map[string]bool{}, dbsClosed: map[string]bool{},
		open: map[string]bool{}, requested: map[string]bool{}}
	p.list.Axis = layout.Vertical
	return p
}

func (p *panel) state(key string) *rowState {
	st := p.rows[key]
	if st == nil {
		st = &rowState{}
		p.rows[key] = st
	}
	return st
}

func (p *panel) isOpen(key string, def bool) bool {
	if v, ok := p.open[key]; ok {
		return v
	}
	return def
}

// ToggleConnection expands or collapses a connection (loading its
// databases when opened).
func (p *panel) toggleConn(c db.Connection) {
	if !p.connOpen[c.ID] {
		p.a.LoadDatabases(c.ID, false)
	}
	p.connOpen[c.ID] = !p.connOpen[c.ID]
}

// buildRows flattens the tree; open database rows ask for their schema once.
func (p *panel) buildRows() []row {
	a := p.a
	var rows []row
	for _, c := range a.conns {
		rows = append(rows, row{kind: rowConn, key: "c:" + c.ID, conn: c, open: p.connOpen[c.ID]})
		if !p.connOpen[c.ID] {
			continue
		}
		e := a.dbs[c.ID]
		label := "Databases"
		if e != nil && !e.loading && e.err == "" {
			label += " (" + strconv.Itoa(len(e.list)) + ")"
		}
		open := !p.dbsClosed[c.ID]
		rows = append(rows, row{kind: rowDatabases, key: "d:" + c.ID, depth: 1, conn: c, text: label, open: open})
		if !open || e == nil {
			continue
		}
		switch {
		case e.loading:
			rows = append(rows, row{kind: rowMessage, key: "dl:" + c.ID, depth: 2, text: "Loading databases…"})
		case e.err != "":
			rows = append(rows, row{kind: rowMessage, key: "de:" + c.ID, depth: 2, text: e.err, errMsg: true})
			// The list is a convenience: the default database still works.
			rows = p.databaseRows(rows, c, db.DatabaseInfo{Name: DefaultDatabase(c), CanConnect: true, Default: true})
		default:
			for _, d := range e.list {
				rows = p.databaseRows(rows, c, d)
			}
		}
	}
	return rows
}

func (p *panel) databaseRows(rows []row, c db.Connection, info db.DatabaseInfo) []row {
	a := p.a
	scratchDB := info.Name
	if info.Default {
		scratchDB = ""
	}
	database := ResolveDatabase(c, scratchDB)
	key := "db:" + c.ID + "\x00" + info.Name
	open := info.CanConnect && p.isOpen(key, info.Default)
	refresh := func() { a.LoadSchema(c.ID, database, true) }
	rows = append(rows, row{kind: rowDatabase, key: key, depth: 2, conn: c, info: info, scratchDB: scratchDB, open: open, refresh: refresh})
	sk := schemaKey(c.ID, database)
	if !open {
		// Opening it again loads again (after an error; DatabaseTree.tsx's
		// effect runs on every open).
		delete(p.requested, sk)
		return rows
	}
	if !p.requested[sk] {
		p.requested[sk] = true
		a.LoadSchema(c.ID, database, false)
	}
	sc := a.schemas[sk]
	switch {
	case sc == nil:
	case sc.loading:
		rows = append(rows, row{kind: rowMessage, key: key + ":l", depth: 3, text: "Loading schema…"})
	case sc.err != "":
		rows = append(rows, row{kind: rowMessage, key: key + ":e", depth: 3, text: sc.err, errMsg: true})
	case len(sc.tables) == 0:
		rows = append(rows, row{kind: rowMessage, key: key + ":n", depth: 3, text: "No tables."})
	case c.Driver == db.ClickHouse:
		rows = p.tableRows(rows, c, scratchDB, key, sc.tables, 3, refresh)
	default:
		var order []string
		by := map[string][]db.Table{}
		for _, t := range sc.tables {
			if _, ok := by[t.Schema]; !ok {
				order = append(order, t.Schema)
			}
			by[t.Schema] = append(by[t.Schema], t)
		}
		for _, s := range order {
			skey := key + "\x00s:" + s
			sOpen := p.isOpen(skey, len(order) == 1)
			rows = append(rows, row{kind: rowSchema, key: skey, depth: 3, conn: c, scratchDB: scratchDB, text: s, count: len(by[s]), open: sOpen})
			if sOpen {
				rows = p.tableRows(rows, c, scratchDB, skey, by[s], 4, refresh)
			}
		}
	}
	return rows
}

func (p *panel) tableRows(rows []row, c db.Connection, scratchDB, parent string, tables []db.Table, depth int, refresh func()) []row {
	for _, t := range tables {
		tkey := parent + "\x00t:" + t.Schema + "." + t.Name
		open := p.isOpen(tkey, false)
		rows = append(rows, row{kind: rowTable, key: tkey, depth: depth, conn: c, scratchDB: scratchDB, table: t, open: open, refresh: refresh})
		if open {
			for _, col := range t.Columns {
				rows = append(rows, row{kind: rowColumn, key: tkey + "\x00" + col.Name, depth: depth + 1, conn: c, scratchDB: scratchDB, table: t, column: col})
			}
		}
	}
	return rows
}

// forget drops the per-connection tree state after a profile change.
func (p *panel) forget(connID string) {
	for k := range p.requested {
		if len(k) > len(connID) && k[:len(connID)+1] == connID+"\x00" {
			delete(p.requested, k)
		}
	}
}

// actions are the menu actions of a row.
func (p *panel) actions(r row) MenuActions {
	a := p.a
	return MenuActions{
		NewConsole: func() { a.NewConsole(r.conn.ID, r.scratchDB, "") },
		Refresh: func() {
			if r.kind == rowConn {
				a.LoadDatabases(r.conn.ID, true)
			} else if r.refresh != nil {
				r.refresh()
			}
		},
		Edit:   func() { a.EditConnection(&r.conn) },
		Remove: func() { a.RemoveConnection(r.conn) },
		Query:  func(sql string) { a.NewConsole(r.conn.ID, r.scratchDB, sql) },
		Copy:   a.copyText,
	}
}

func (p *panel) menu(r row) []shell.MenuItem {
	d := string(r.conn.Driver)
	acts := p.actions(r)
	switch r.kind {
	case rowConn:
		return ConnectionMenu(r.conn, acts)
	case rowDatabase:
		return DatabaseMenu(d, r.info, acts)
	case rowSchema:
		return SchemaMenu(d, r.text, acts)
	case rowTable:
		return TableMenu(d, r.table, acts)
	case rowColumn:
		return ColumnMenu(d, r.table, r.column, acts)
	}
	return nil
}

func (p *panel) clicked(r row, n int) {
	switch r.kind {
	case rowConn:
		p.toggleConn(r.conn)
	case rowDatabases:
		p.dbsClosed[r.conn.ID] = !p.dbsClosed[r.conn.ID]
	case rowDatabase:
		if r.info.CanConnect {
			p.open[r.key] = !r.open
		}
	case rowSchema:
		p.open[r.key] = !r.open
	case rowTable:
		if n >= 2 {
			p.a.NewConsole(r.conn.ID, r.scratchDB, PreviewQuery(string(r.conn.Driver), r.table))
			return
		}
		p.open[r.key] = !r.open
	}
}

// Layout draws the panel.
func (p *panel) Layout(gtx C) D {
	a := p.a
	shell.FillMax(gtx, a.s.Color("--bg-sidebar"))
	if p.add.Clicked() || p.addEmpty.Clicked() {
		a.EditConnection(nil)
	}
	rows := p.buildRows()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(p.header),
		layout.Flexed(1, func(gtx C) D {
			if len(a.conns) == 0 {
				return a.kit.Empty(gtx, controls.EmptyProps{Title: "No connections yet", Action: func(gtx C) D {
					return p.addEmpty.Layout(gtx, a.kit, controls.ButtonProps{Label: "Add PostgreSQL or ClickHouse", Variant: controls.Ghost, Size: controls.SM})
				}})
			}
			return material.List(a.s.Mat, &p.list).Layout(gtx, len(rows), func(gtx C, i int) D { return p.row(gtx, rows[i]) })
		}))
}

func (p *panel) header(gtx C) D {
	a := p.a
	k := a.kit
	return layout.Inset{Left: 10, Right: 4, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return k.Text(gtx, "DATABASES", controls.TextStyle{Size: 11, Weight: font.SemiBold, Color: k.C("--fg-muted")})
			}),
			layout.Rigid(func(gtx C) D {
				if p.add.Hovered() {
					a.s.Tooltip("New connection")
				}
				return p.add.Layout(gtx, k, controls.IconButtonProps{Icon: "plus", Variant: controls.Ghost, Size: controls.SM})
			}))
	})
}

const rowHeight = 22

func (p *panel) row(gtx C, r row) D {
	a := p.a
	st := p.state(r.key)
	h := gtx.Dp(rowHeight)
	size := image.Pt(gtx.Constraints.Max.X, h)
	locked := r.kind == rowDatabase && !r.info.CanConnect
	for {
		e, ok := st.click.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick && !locked {
			p.clicked(r, e.NumClicks)
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &st.menu, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			if items := p.menu(r); len(items) > 0 {
				a.s.OpenMenu(items)
			}
		}
	}
	if st.hovered && !locked && r.kind != rowMessage {
		shell.Fill(gtx, a.s.Color("--bg-hover"), image.Rectangle{Max: size})
	}
	func() {
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
		if r.kind != rowMessage {
			st.click.Add(gtx.Ops)
		}
		event.Op(gtx.Ops, &st.menu)
	}()
	g := gtx
	g.Constraints = layout.Exact(size)
	layout.Inset{Left: unit.Dp(6 + 12*r.depth), Right: 6}.Layout(g, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
		return p.rowContent(gtx, r, st)
	})
	func() {
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		st.hovered = st.hover.Update(gtx.Source)
		st.hover.Add(gtx.Ops)
	}()
	if st.hovered {
		if tip := p.tip(r); tip != "" {
			a.s.Tooltip(tip)
		}
	}
	return D{Size: size}
}

func (p *panel) tip(r row) string {
	switch r.kind {
	case rowConn:
		c := r.conn
		return c.User + "@" + c.Host + ":" + strconv.Itoa(c.Port) + "/" + DefaultDatabase(c)
	case rowDatabase:
		if !r.info.CanConnect {
			return "No CONNECT privilege on this database"
		}
		if r.info.Default {
			return "Default database of this connection"
		}
	case rowTable:
		return r.table.Kind + " · double-click to preview"
	case rowMessage:
		if r.errMsg {
			return r.text
		}
	}
	return ""
}

func (p *panel) rowContent(gtx C, r row, st *rowState) D {
	a := p.a
	k := a.kit
	text := func(s, colorVar string, w font.Weight, italic bool) layout.FlexChild {
		return layout.Flexed(1, func(gtx C) D {
			return k.Text(gtx, s, controls.TextStyle{Size: 13, Weight: w, Italic: italic, Color: k.C(colorVar)})
		})
	}
	hoverActs := func(list ...layout.FlexChild) []layout.FlexChild {
		if !st.hovered {
			return nil
		}
		return list
	}
	var kids []layout.FlexChild
	switch r.kind {
	case rowConn:
		kids = append(kids, p.twisty(r.open), p.driverBadge(r.conn.Driver), text(r.conn.Name, "--fg", font.Normal, false))
		if r.conn.ReadOnly {
			kids = append(kids, p.badge("RO", "--fg-muted"))
		}
		acts := p.actions(r)
		kids = append(kids, hoverActs(
			p.action(st, 0, "terminal", "New SQL console", acts.NewConsole),
			p.action(st, 1, "refresh", "Refresh databases", acts.Refresh),
			p.action(st, 2, "pencil", "Edit", acts.Edit),
			p.action(st, 3, "close", "Delete", acts.Remove))...)
	case rowDatabases:
		kids = append(kids, p.twisty(r.open), text(r.text, "--fg", font.Normal, false))
	case rowMessage:
		c := "--fg-muted"
		if r.errMsg {
			c = "--danger"
		}
		kids = append(kids, layout.Rigid(layout.Spacer{Width: 16}.Layout), text(r.text, c, font.Normal, false))
	case rowDatabase:
		if !r.info.CanConnect {
			kids = append(kids, layout.Rigid(layout.Spacer{Width: 16}.Layout), p.icon("lock", "--fg-faint"), text(r.info.Name, "--fg-faint", font.Normal, false))
			break
		}
		w := font.Normal
		if r.info.Default {
			w = font.Bold
		}
		acts := p.actions(r)
		kids = append(kids, p.twisty(r.open), p.icon("database", "--fg-muted"), text(r.info.Name, "--fg", w, false))
		kids = append(kids, hoverActs(
			p.action(st, 0, "terminal", "New SQL console in this database", acts.NewConsole),
			p.action(st, 1, "refresh", "Refresh schema", acts.Refresh))...)
	case rowSchema:
		kids = append(kids, p.twisty(r.open), text(r.text, "--fg", font.Normal, false), p.badge(strconv.Itoa(r.count), "--fg-muted"))
	case rowTable:
		isView := len(r.table.Kind) >= 4 && containsView(r.table.Kind)
		kids = append(kids, p.twisty(r.open), text(r.table.Name, "--fg", font.Normal, isView))
	case rowColumn:
		kids = append(kids, layout.Rigid(layout.Spacer{Width: 16}.Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
					return k.Text(gtx, r.column.Name, controls.TextStyle{Size: 13, Color: k.C("--fg")})
				})
			}),
			text(r.column.Type, "--fg-faint", font.Normal, false))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
}

func containsView(kind string) bool {
	for i := 0; i+4 <= len(kind); i++ {
		if kind[i:i+4] == "view" {
			return true
		}
	}
	return false
}

func (p *panel) icon(name, colorVar string) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Right: 5}.Layout(gtx, func(gtx C) D { return p.a.kit.Icon(gtx, name, 13, p.a.s.Color(colorVar)) })
	})
}

// driverBadge is .driver-badge: PG or CH, in the --badge-blue and
// --badge-amber colours.
func (p *panel) driverBadge(d db.Driver) layout.FlexChild {
	fg, bg := "--badge-blue-fg", "--badge-blue-bg"
	text := "PG"
	if d == db.ClickHouse {
		fg, bg, text = "--badge-amber-fg", "--badge-amber-bg", "CH"
	}
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
			return layout.W.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return badgeBox(gtx, p.a.kit, text, p.a.s.Color(fg), p.a.s.Color(bg))
			})
		})
	})
}

func (p *panel) badge(text, colorVar string) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return drawBadge(gtx, p.a.kit, text, p.a.s.Color(colorVar)) })
	})
}

// drawBadge draws small bold text on a tint of c.
func drawBadge(gtx C, k *controls.Kit, text string, c color.NRGBA) D {
	// Centred vertically in the row.
	return layout.W.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		bg := c
		bg.A = 40
		return badgeBox(gtx, k, text, c, bg)
	})
}

func badgeBox(gtx C, k *controls.Kit, text string, c, bg color.NRGBA) D {
	m := shell.Record(gtx, func(gtx C) D {
		return layout.Inset{Left: 4, Right: 4, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
			return k.Text(gtx, text, controls.TextStyle{Size: 9, Weight: font.Bold, Color: c})
		})
	})
	shell.FillRRect(gtx, bg, image.Rectangle{Max: m.Dims.Size}, gtx.Dp(3))
	m.Call.Add(gtx.Ops)
	return m.Dims
}

func (p *panel) twisty(open bool) layout.FlexChild {
	return layout.Rigid(func(gtx C) D { return twisty(gtx, p.a.s.Color("--fg-muted"), open) })
}

func twisty(gtx C, col color.NRGBA, open bool) D {
	s := gtx.Dp(14)
	var path clip.Path
	path.Begin(gtx.Ops)
	f := float32(s)
	if open {
		path.MoveTo(f32.Pt(f*0.25, f*0.38))
		path.LineTo(f32.Pt(f*0.75, f*0.38))
		path.LineTo(f32.Pt(f*0.5, f*0.68))
	} else {
		path.MoveTo(f32.Pt(f*0.38, f*0.25))
		path.LineTo(f32.Pt(f*0.68, f*0.5))
		path.LineTo(f32.Pt(f*0.38, f*0.75))
	}
	path.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: path.End()}.Op())
	return D{Size: image.Pt(s+gtx.Dp(2), s)}
}

func (p *panel) action(st *rowState, i int, icon, tip string, run func()) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		c := &st.acts[i]
		for {
			e, ok := c.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind == gesture.KindClick {
				run()
			}
		}
		s := gtx.Dp(20)
		box := image.Rectangle{Max: image.Pt(s, s)}
		if c.Hovered() {
			shell.FillRRect(gtx, p.a.s.Color("--bg-active"), box, gtx.Dp(4))
			p.a.s.Tooltip(tip)
		}
		o := op.Offset(image.Pt((s-gtx.Dp(14))/2, (s-gtx.Dp(14))/2)).Push(gtx.Ops)
		p.a.kit.Icon(gtx, icon, 14, p.a.s.Color("--fg-muted"))
		o.Pop()
		func() {
			defer clip.Rect(box).Push(gtx.Ops).Pop()
			c.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
		}()
		return D{Size: box.Max}
	})
}
