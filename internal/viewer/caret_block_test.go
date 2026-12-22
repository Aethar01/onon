package viewer

import (
	"fmt"
	"strings"
	"testing"

	"onon/internal/testpdf"
)

// tableApp shows a page with a table, drawn a column at a time and 150pt
// apart, over a second page.
func tableApp(t *testing.T, columns ...[]string) *App {
	t.Helper()
	var content strings.Builder
	content.WriteString("BT /F1 12 Tf")
	for x, column := range columns {
		for y, cell := range column {
			if cell != "" {
				fmt.Fprintf(&content, " 1 0 0 1 %d %d Tm (%s) Tj", 72+150*x, 700-20*y, cell)
			}
		}
	}
	content.WriteString(" ET")
	stream := func(s string) string { return fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(s), s) }
	page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 3 0 R>>>>/Contents %d 0 R>>"
	app := tabsApp(t, testpdf.WriteObjects(t, []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[4 0 R 6 0 R]/Count 2>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
		fmt.Sprintf(page, 5), stream(content.String()),
		fmt.Sprintf(page, 7), stream("BT /F1 12 Tf 72 700 Td (second page) Tj ET"),
	}))
	app.setKeyBindings(app.config.KeyBindings)
	return app
}

func TestSelectBlock(t *testing.T) {
	table := [][]string{
		{"Name", "Ada", "Grace", "Alan"},
		{"Born", "1815", "", "1912"},
		{"Field", "engines", "compilers", "machines"},
	}
	for _, tt := range []struct {
		name, keys, want string
	}{
		{"one character", "v <C-v>", "N"},
		{"part of a column", "v <C-v> l j", "Na\nAd"},
		{"a column by its widest cell", "v j j <C-v> $ j", "Grace\nAlan"},
		{"over a short line", "v $ <C-v> 0 j j j", "Name\nAda\nGrace\nAlan"},
		{"along the row to the next column", "v <C-v> 4 l", "Name\tB"},
		{"back along it", "v <C-v> 6 l 3 h", "Name"},
		{"over an empty cell", "v <C-v> 4 l <C-v> j <C-v> $ j", "1815\n1912"},
		{"back up", "v <C-v> 3 j 2 k", "N\nA"},
		{"from characters", "v v l j <C-v>", "Na\nAd"},
		{"stopping", "v <C-v> l <C-v>", ""},
		{"no further than the page", "v j j j <C-v> 9 j 3 l", "Alan"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := tableApp(t, table...)
			tokens(app, strings.Fields(tt.keys)...)
			if got := app.selection.text; got != tt.want {
				t.Fatalf("%s selected %q, want %q", tt.keys, got, tt.want)
			}
		})
	}

	// Rows are put together though the text runs down the columns, and the
	// empty cell keeps its place.
	app := tableApp(t, table...)
	tokens(app, "v")
	start, _ := app.posNear(0, quadEdge(app.charAt(app.caret.at).Quad, 0))
	tokens(app, "}", "}", "$")
	end := caretPos{0, len(app.caretPage(0).chars) - 1}
	app.caret.at = start
	app.runAction("select_block")
	app.placeCaret(end)
	app.refreshStaleSelection()
	want := "Name\tBorn\tField\nAda\t1815\tengines\nGrace\t\tcompilers\nAlan\t1912\tmachines"
	if app.selection.text != want {
		t.Fatalf("the table is %q, want %q", app.selection.text, want)
	}
	if len(app.selection.parts) != 1 || len(app.selection.parts[0].quads) != 11 {
		t.Fatalf("parts %+v, want a quad for each of 11 cells", app.selection.parts)
	}
	tokens(app, "J")
	if app.caret.at.page != 0 || app.selection.text != want {
		t.Fatalf("the next page moved the block to %+v, %q", app.caret.at, app.selection.text)
	}
	tokens(app, "H")
	if app.caret == nil || app.selection.text != want || app.activeModalUIView() == nil {
		t.Fatal("highlighting did not keep the block for the colour menu")
	}
}
