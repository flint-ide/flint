package database

import (
	"strconv"

	"gioui.org/layout"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// connForm is the connection form (sidebar/ConnectionForm.tsx), shown in a
// modal. Passwords go straight to the OS keyring.
type connForm struct {
	a       *Area
	initial *db.Connection
	conn    db.Connection
	close   func()

	driver                           controls.Select
	name, host, port, database, user controls.Input
	password                         controls.Input
	tls, insecure, readOnly          controls.Checkbox
	test, cancel, save               controls.Button

	passwordTouched bool
	status          string // "", "busy", "ok", "error"
	message         string
	focused         bool
}

// EditConnection opens the form for a profile, or for a new one (nil).
func (a *Area) EditConnection(c *db.Connection) {
	f := &connForm{a: a}
	if c != nil {
		cp := *c
		f.initial, f.conn = &cp, cp
	} else {
		f.conn = db.Connection{Driver: db.Postgres, Host: "localhost"}
		f.passwordTouched = true
	}
	f.driver.Value = string(f.conn.Driver)
	f.name.SetText(f.conn.Name)
	f.host.SetText(f.conn.Host)
	if f.conn.Port != 0 {
		f.port.SetText(strconv.Itoa(f.conn.Port))
	}
	f.database.SetText(f.conn.Database)
	f.user.SetText(f.conn.User)
	f.tls.Checked, f.insecure.Checked, f.readOnly.Checked = f.conn.TLS, f.conn.TLSInsecure, f.conn.ReadOnly
	title := "New connection"
	if c != nil {
		title = "Edit " + c.Name
	}
	a.form = f
	f.close = a.s.OpenModal(shell.Modal{Title: title, Width: 480, Content: f.layout, OnClose: func() { a.form = nil }})
}

// collect reads the fields into conn.
func (f *connForm) collect() {
	c := &f.conn
	c.Driver = db.Driver(f.driver.Value)
	c.Name, c.Host, c.Database, c.User = f.name.Text(), f.host.Text(), f.database.Text(), f.user.Text()
	c.Port, _ = strconv.Atoi(f.port.Text())
	c.TLS, c.ReadOnly = f.tls.Checked, f.readOnly.Checked
	c.TLSInsecure = c.TLS && f.insecure.Checked
}

func (f *connForm) done() {
	f.a.form = nil
	f.close()
}

func (f *connForm) runTest() {
	f.collect()
	c, pw, upd := f.conn, f.password.Text(), f.passwordTouched
	f.status, f.message = "busy", "Testing…"
	shell.Go(f.a.s, func() (struct{}, error) { return struct{}{}, f.a.b.TestConnection(c, pw, upd) }, func(_ struct{}, err error) {
		if err != nil {
			f.status, f.message = "error", err.Error()
			return
		}
		f.status, f.message = "ok", "Connection OK"
	})
}

func (f *connForm) runSave() {
	f.collect()
	c, pw, upd := f.conn, f.password.Text(), f.passwordTouched
	f.status, f.message = "busy", "Saving…"
	shell.Go(f.a.s, func() (db.Connection, error) { return f.a.b.SaveConnection(c, pw, upd) }, func(saved db.Connection, err error) {
		if err != nil {
			f.status, f.message = "error", err.Error()
			return
		}
		f.a.upsert(saved)
		f.done()
	})
}

func (f *connForm) layout(gtx C) D {
	a := f.a
	k := a.kit
	if !f.focused {
		f.focused = true
		f.name.Focus(gtx)
	}
	if f.driver.Changed() {
		f.port.SetText("") // the default port of the other driver
	}
	if f.tls.Changed() {
		f.insecure.Checked = false
		f.port.SetText("")
	}
	if f.password.Changed() {
		f.passwordTouched = true
	}
	busy := f.status == "busy"
	if f.test.Clicked() && !busy {
		f.runTest()
	}
	if f.cancel.Clicked() {
		f.done()
		return D{}
	}
	submitted := false
	for _, in := range []*controls.Input{&f.name, &f.host, &f.port, &f.database, &f.user, &f.password} {
		if _, ok := in.Submitted(); ok {
			submitted = true
		}
	}
	if (f.save.Clicked() || submitted) && !busy {
		f.runSave()
	}
	ch := f.driver.Value == string(db.ClickHouse)
	defPort, dbHint := "5432", "postgres"
	if ch {
		defPort, dbHint = "8123", "default"
		if f.tls.Checked {
			defPort = "8443"
		}
	}
	pwHint := ""
	if !f.passwordTouched {
		pwHint = "•••••• (stored in " + a.keyringName() + ")"
	}
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	pair := func(l, r layout.Widget, rw float32) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx, layout.Flexed(1-rw, l), layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Flexed(rw, r))
		})
	}
	input := func(in *controls.Input, p controls.InputProps) layout.Widget {
		return func(gtx C) D { p.Size = controls.SM; return in.Layout(gtx, k, p) }
	}
	check := func(c *controls.Checkbox, label string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 14}.Layout(gtx, func(gtx C) D { return c.Layout(gtx, k, controls.CheckboxProps{Label: label}) })
		})
	}
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return k.Text(gtx, "Driver", controls.TextStyle{Size: 14}) }),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(func(gtx C) D {
					return f.driver.Layout(gtx, k, controls.SelectProps{Size: controls.SM, Block: true, Options: []controls.Option{
						{Value: string(db.Postgres), Label: "PostgreSQL", Hint: "PG"},
						{Value: string(db.ClickHouse), Label: "ClickHouse", Hint: "CH"},
					}})
				}))
		}),
		gap,
		layout.Rigid(input(&f.name, controls.InputProps{Label: "Name", Placeholder: "prod-analytics"})),
		gap,
		pair(input(&f.host, controls.InputProps{Label: "Host"}), input(&f.port, controls.InputProps{Label: "Port", Kind: controls.InputNumber, Placeholder: defPort}), 0.3),
		gap,
		layout.Rigid(input(&f.database, controls.InputProps{Label: "Default database", Helper: "Optional: every database on the server is listed", Placeholder: dbHint})),
		gap,
		pair(input(&f.user, controls.InputProps{Label: "User"}), input(&f.password, controls.InputProps{Label: "Password", Kind: controls.InputPassword, Placeholder: pwHint}), 0.5),
		gap,
		layout.Rigid(func(gtx C) D {
			kids := []layout.FlexChild{check(&f.tls, "TLS")}
			if f.tls.Checked {
				kids = append(kids, layout.Rigid(func(gtx C) D {
					d := layout.Inset{Right: 14}.Layout(gtx, func(gtx C) D {
						return f.insecure.Layout(gtx, k, controls.CheckboxProps{Label: "Don't verify certificate (insecure)"})
					})
					return d
				}))
			}
			kids = append(kids, check(&f.readOnly, "Read-only"))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
		}),
	}
	if f.status != "" {
		col := "--fg-muted"
		switch f.status {
		case "error":
			col = "--danger"
		case "ok":
			col = "--ok"
		}
		kids = append(kids, gap, layout.Rigid(func(gtx C) D {
			return k.Text(gtx, f.message, controls.TextStyle{Size: 13, Wrap: true, Color: k.C(col)})
		}))
	}
	kids = append(kids, layout.Rigid(layout.Spacer{Height: 16}.Layout), layout.Rigid(func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return f.test.Layout(gtx, k, controls.ButtonProps{Label: "Test", Variant: controls.Plain, Size: controls.SM, Disabled: busy})
			}),
			layout.Flexed(1, layout.Spacer{}.Layout),
			layout.Rigid(func(gtx C) D {
				return f.cancel.Layout(gtx, k, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				return f.save.Layout(gtx, k, controls.ButtonProps{Label: "Save", Variant: controls.Primary, Size: controls.SM, Disabled: busy})
			}))
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}
