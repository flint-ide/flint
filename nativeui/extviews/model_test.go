package extviews

import (
	"encoding/json"
	"testing"
)

func TestDecodeDocExamples(t *testing.T) {
	t.Run("tree (protocol.md, view/resolve)", func(t *testing.T) {
		v := mustDecode(t, docTree)
		if v.Kind != "tree" || len(v.Items) != 1 {
			t.Fatalf("%+v", v)
		}
		it := v.Items[0]
		if it.ID != "ABC-1" || it.Description != "In progress" || it.Icon != "checkbox" || it.HasChildren {
			t.Errorf("item = %+v", it)
		}
		if len(it.Actions) != 1 || it.Actions[0] != (Action{ID: "open", Label: "Open in Browser"}) {
			t.Errorf("actions = %+v", it.Actions)
		}
		if it.Command == nil || it.Command.ID != "acme.jira.open" {
			t.Fatalf("command = %+v", it.Command)
		}
		var args map[string]string
		if err := json.Unmarshal(it.Command.Args, &args); err != nil || args["key"] != "ABC-1" {
			t.Errorf("args = %s", it.Command.Args)
		}
	})
	t.Run("message (view/resolve)", func(t *testing.T) {
		v := mustDecode(t, docMessage)
		if v.Kind != "message" || v.Text != "Sign in to Jira first." || len(v.Actions) != 1 || v.Actions[0].ID != "signin" {
			t.Errorf("%+v", v)
		}
	})
	t.Run("table (Table views)", func(t *testing.T) {
		v := mustDecode(t, docTable)
		tb := v.Table
		if tb == nil || len(tb.Columns) != 4 || len(tb.Rows) != 2 {
			t.Fatalf("%+v", v)
		}
		if tb.Columns[3].Badges["Done"] != "ok" || tb.Columns[1].Align != "end" {
			t.Errorf("columns = %+v", tb.Columns)
		}
		if tb.Rows[0].Cells[1] != 3.0 || tb.Rows[1].Cells[1] != nil {
			t.Errorf("cells = %#v %#v", tb.Rows[0].Cells, tb.Rows[1].Cells)
		}
		if tb.Sort == nil || tb.Sort.Column != "updated" || !tb.Sort.Descending || len(tb.Actions) != 1 {
			t.Errorf("sort = %+v, actions = %+v", tb.Sort, tb.Actions)
		}
	})
	t.Run("form (Form views)", func(t *testing.T) {
		b, err := json.Marshal(docForm(t)) // a host.View marshals to JSON and decodes here
		if err != nil {
			t.Fatal(err)
		}
		v := mustDecode(t, string(b))
		if v.Form == nil || v.Form.Submit != "Add Comment" || len(v.Form.Fields) != 4 {
			t.Fatalf("%+v", v.Form)
		}
		c := v.Form.Fields[0]
		if c.Property.Key != "comment" || c.Property.MaxLength != 4000 || !c.Multiline || !c.Required {
			t.Errorf("comment = %+v", c)
		}
		if p := v.Form.Fields[2].Property; len(p.Enum) != 3 || v.Form.Fields[2].Value != "normal" {
			t.Errorf("priority = %+v", p)
		}
		if !v.Form.Fields[3].Secret {
			t.Error("token must be secret")
		}
	})
	t.Run("chart (Chart views)", func(t *testing.T) {
		v := mustDecode(t, docChart)
		c := v.Chart
		if c == nil || c.Type != "line" || c.X.Type != "date" || c.Y.Min == nil || *c.Y.Min != 0 || len(c.Series) != 2 {
			t.Fatalf("%+v", v)
		}
		if p := c.Series[0].Points[1]; p.X != 1791417600000.0 || p.Y != 11 {
			t.Errorf("point = %+v", p)
		}
	})
}

func TestDecodeRejectsGarbage(t *testing.T) {
	if _, err := Decode([]byte(`{"kind": 3}`)); err == nil {
		t.Error("want an error")
	}
}
