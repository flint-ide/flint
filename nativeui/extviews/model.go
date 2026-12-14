// Package extviews draws the declarative views of Flint's level-2 extensions
// (tree, list, table, form, chart and message) with Gio.
//
// The contract is docs/design/extensions.md ("Component catalog") and
// site/extensions/protocol.md (view/resolve, view/action, form/submit). The
// web UI draws the same views in frontend/src/features/extensions
// (ExtensionPanel, DeclarativeView, ViewTable, ViewForm, ViewChart) and
// frontend/src/lib/viewTable.ts and chartScale.ts; the behaviour here follows
// those files.
//
// # The model
//
// What the widgets draw is internal/extensions/host.View: the answer to
// view/resolve after Flint's host cleaned it (limits, control characters,
// typed cells and points). The types in model.go are aliases of the host's.
package extviews

import (
	"encoding/json"
	"fmt"

	"flint/internal/extensions/host"
)

// The model types are Flint's own (internal/extensions/host: views.go,
// richviews.go, toolbar.go), aliased so call sites read naturally.
type (
	// View is a panel's or a tab's content: tree or list items, a table, a form,
	// a chart or a message, with an optional toolbar, banners and tab title.
	View = host.View
	// Item is a row of a tree or list.
	Item = host.Item
	// Action is a button or context menu entry; choosing it sends view/action.
	Action = host.Action
	// CommandRef is a command of the extension and its arguments.
	CommandRef = host.CommandRef
	// Table is a table view (protocol.md, "Table views").
	Table = host.Table
	// Column is a table column; it types its cells.
	Column = host.Column
	// Row is a table row; Cells are in the order of the columns.
	Row = host.Row
	// TableSort is the column a table is sorted by.
	TableSort = host.TableSort
	// Form is a form view (protocol.md, "Form views").
	Form = host.Form
	// FormField is a form field: a manifest.Property plus how to draw it.
	FormField = host.FormField
	// FormResult is what a form submit came to.
	FormResult = host.FormResult
	// Chart is a chart view (protocol.md, "Chart views").
	Chart = host.Chart
	// ChartXAxis is the x axis of a chart.
	ChartXAxis = host.ChartXAxis
	// ChartYAxis is the y axis of a chart.
	ChartYAxis = host.ChartYAxis
	// Series is one line, area or group of bars.
	Series = host.Series
	// Point is a chart value.
	Point = host.Point
	// Control is a toolbar control: select, choice, text, button or filter.
	Control = host.Control
	// Option is an entry of a select or a choice.
	Option = host.Option
	// Banner is a notice between the toolbar and the content.
	Banner = host.Banner
)

// Decode reads a host.View that was marshalled to JSON.
func Decode(data []byte) (View, error) {
	var v View
	if err := json.Unmarshal(data, &v); err != nil {
		return View{}, fmt.Errorf("extviews: view: %w", err)
	}
	return v, nil
}
