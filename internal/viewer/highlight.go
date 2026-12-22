package viewer

import (
	"fmt"
	"strconv"

	"onon/internal/config"
	"onon/internal/keys"
	"onon/internal/mupdf"
)

// Marking turns the selection into annotations, one on each page of it, in a
// colour chosen from annotation_colors.

func (a *App) annotationPalette() [][3]uint8 {
	var palette [][3]uint8
	for _, raw := range a.config.AnnotationColors {
		if c, err := config.ParseColor(raw); err == nil {
			palette = append(palette, c)
		}
	}
	return palette
}

// pickHighlightColor opens the colour picker for highlighting the selection,
// which also offers the other ways of marking it, in the last colour.
func (a *App) pickHighlightColor() {
	palette, ok := a.markReady()
	if !ok {
		return
	}
	others := []mupdf.AnnotationKind{mupdf.AnnotationUnderline, mupdf.AnnotationStrikeOut}
	a.pickColor("Highlight", palette, []string{"Underline", "Strike out"}, false, func(i int) {
		if i < len(palette) {
			a.highlightSelection(i)
		} else {
			a.markSelection(others[i-len(palette)])
		}
	})
}

// pickColor offers palette as swatch rows, and others after them with the
// last colour used, and calls apply with the index chosen, over the menu open
// if over. A row's number picks it directly; the last colour is preselected.
func (a *App) pickColor(title string, palette [][3]uint8, others []string, over bool, apply func(int)) {
	last := clampInt(a.highlightColor, 0, len(palette)-1)
	rows := make([]uiRow, 0, len(palette)+len(others))
	add := func(text string, c [3]uint8) {
		i := len(rows)
		rows = append(rows, uiRow{index: i, key: strconv.Itoa(i + 1), text: text, value: strconv.Itoa(i), swatch: &config.Color{RGB: c, Alpha: 1}})
	}
	for _, c := range palette {
		add(fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]), c)
	}
	for _, text := range others {
		add(text, palette[last])
	}
	show := a.showRowList
	if over {
		show = a.showRowListOver
	}
	show("color-picker", title, rows, 30, 40, func(view *uiView) {
		view.searchable = false
		view.selected = last
		view.keyHook = func(a *App, key keys.Key, repeat bool) bool {
			n, err := strconv.Atoi(key.String())
			if err != nil || n < 1 || n > len(rows) || repeat {
				return false
			}
			a.closeUIView(view, false)
			apply(n - 1)
			return true
		}
		view.onSelect = func(a *App, row uiRow) {
			a.closeUIView(view, false)
			n, _ := strconv.Atoi(row.value)
			apply(n)
		}
	})
}

// highlightSelection highlights the selection in palette colour index.
func (a *App) highlightSelection(index int) {
	if palette, ok := a.markReady(); ok {
		a.highlightColor = clampInt(index, 0, len(palette)-1)
		a.markSelection(mupdf.AnnotationHighlight)
	}
}

// markReady reports whether the selection can be marked, with the palette to
// pick from, explaining in the status bar when it cannot.
func (a *App) markReady() ([][3]uint8, bool) {
	a.refreshStaleSelection()
	palette := a.annotationPalette()
	switch {
	case a.selection.empty():
		a.message = "select text to mark"
	case !a.canAnnotate():
	case len(palette) == 0:
		a.message = "annotation_colors has no valid colours"
	default:
		return palette, true
	}
	return nil, false
}

// markSelection marks the selection as kind in the last colour used.
func (a *App) markSelection(kind mupdf.AnnotationKind) {
	palette, ok := a.markReady()
	if !ok {
		return
	}
	if err := a.markParts(kind, a.selection.parts, palette, ""); err != nil {
		a.message = err.Error()
		return
	}
	a.selectionMarked()
	a.message = map[mupdf.AnnotationKind]string{
		mupdf.AnnotationHighlight: "highlighted", mupdf.AnnotationUnderline: "underlined", mupdf.AnnotationStrikeOut: "struck out",
	}[kind]
}

// markParts marks parts of the text as kind in the last colour used, with
// note on the first.
func (a *App) markParts(kind mupdf.AnnotationKind, parts []selectionPart, palette [][3]uint8, note string) error {
	color := palette[clampInt(a.highlightColor, 0, len(palette)-1)]
	for _, part := range parts {
		if _, err := a.addAnnotation(part.page, kind, part.quads, color, note); err != nil {
			return err
		}
		note = ""
	}
	return nil
}

// addAnnotation adds an annotation, returning its ID, and shows a highlight
// at once, before its page is drawn again.
func (a *App) addAnnotation(page int, kind mupdf.AnnotationKind, quads []mupdf.Quad, color [3]uint8, note string) (int, error) {
	id, err := a.doc.AddAnnotation(page, kind, quads, color, note)
	if err != nil {
		return 0, err
	}
	if kind == mupdf.AnnotationHighlight {
		if a.annots.fresh == nil {
			a.annots.fresh = map[int][]freshHighlight{}
		}
		a.annots.fresh[page] = append(a.annots.fresh[page], freshHighlight{quads, color})
	}
	a.pageEdited(page)
	return id, nil
}

// selectionMarked puts away a selection made into annotations, going back to
// the cursor if it was made with one.
func (a *App) selectionMarked() {
	if a.caret != nil {
		a.caret.mode = caretMoving
	}
	a.clearSelection()
}

// pageEdited re-renders an edited page and marks the document unsaved.
func (a *App) pageEdited(page int) {
	a.bumpPageRevision(page)
	a.markEdited()
	a.annotationsChanged(page)
	a.pendingRedraw = true
}

// bumpPageRevision makes a page's cached tiles stale so it re-renders.
func (a *App) bumpPageRevision(page int) {
	if a.pageRevisions == nil {
		a.pageRevisions = map[int]int{}
	}
	a.pageRevisions[page]++
	a.pageRevSeq++
}
