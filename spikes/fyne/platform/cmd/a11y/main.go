// Command a11y is a window of common Fyne widgets used to dump the accessibility tree a
// screen reader sees (see REPORT.md, P1). Build with and without -tags accessibility.
package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

func main() {
	a := app.New()
	w := a.NewWindow("A11y probe")
	entry := widget.NewEntry()
	entry.SetPlaceHolder("Search files")
	list := widget.NewList(func() int { return 3 }, func() fyne.CanvasObject { return widget.NewLabel("row") },
		func(i widget.ListItemID, o fyne.CanvasObject) {
			o.(*widget.Label).SetText([]string{"alpha.go", "beta.go", "gamma.go"}[i])
		})
	tree := widget.NewTreeWithStrings(map[string][]string{"": {"src", "docs"}, "src": {"main.go"}})
	w.SetContent(container.NewBorder(
		container.NewVBox(widget.NewLabel("Explorer"), widget.NewButton("Open folder", func() {}), entry, widget.NewCheck("Match case", nil), widget.NewSelect([]string{"a", "b"}, nil)),
		nil, nil, nil, container.NewGridWithRows(2, list, tree)))
	w.Resize(fyne.NewSize(500, 500))
	w.ShowAndRun()
}
