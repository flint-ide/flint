// Command markdown renders a Markdown fixture with Fyne's widget.RichText.
//
//	go run ./cmd/markdown [-file fixtures/markdown.md] [-theme dark|light]
package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"flint/spikes/fyne/platform/ext"
)

func main() {
	file := flag.String("file", "fixtures/markdown.md", "Markdown file")
	th := flag.String("theme", "dark", "dark or light")
	flag.Parse()
	b, err := os.ReadFile(*file)
	if err != nil {
		panic(err)
	}
	img, _ := filepath.Abs(filepath.Join(filepath.Dir(*file), "sample.png"))
	src := strings.ReplaceAll(string(b), "{{img}}", img)

	a := app.New()
	colors := ext.Dark
	if *th == "light" {
		colors = ext.Light
	}
	a.Settings().SetTheme(&ext.FlintTheme{Base: theme.DefaultTheme(), Colors: colors})
	w := a.NewWindow("RichText Markdown")
	rt := widget.NewRichTextFromMarkdown(src)
	rt.Wrapping = fyne.TextWrapWord
	w.SetContent(container.NewVScroll(container.NewPadded(rt)))
	w.Resize(fyne.NewSize(760, 1000))
	w.ShowAndRun()
}
