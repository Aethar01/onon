package viewer

import (
	"slices"
	"strings"
	"time"

	"onon/internal/config"
	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// A note is an annotation's text, typed in a prompt as a form's is.

const (
	noteWidth = 380 // the most a preview's text takes, in logical pixels
	noteIcon  = 16  // the side of a note's icon, in points, as MuPDF draws it
)

// newNotePlace is where a new note goes: in the margin beside the cursor's
// line, on whichever side has no text, or on the pointer.
func (a *App) newNotePlace() (int, mupdf.Rect, bool) {
	at := func(x, y float64) mupdf.Rect { // x and y being its middle
		const half = noteIcon / 2.0
		return mupdf.Rect{X0: float32(x - half), Y0: float32(y - half), X1: float32(x + half), Y1: float32(y + half)}
	}
	within := func(r, b mupdf.Rect) mupdf.Rect {
		x := max(float64(b.X0), min(float64(r.X0), float64(b.X1)-noteIcon))
		y := max(float64(b.Y0), min(float64(r.Y0), float64(b.Y1)-noteIcon))
		return at(x+noteIcon/2.0, y+noteIcon/2.0)
	}
	if a.caret == nil {
		page, point, ok := a.pagePointAtScreen(float64(a.pointer.X), float64(a.pointer.Y))
		if !ok {
			return 0, mupdf.Rect{}, false
		}
		return page, within(at(point.X, point.Y), a.pageMetrics[page].bounds), true
	}
	page, line := a.caret.at.page, a.lineAt(a.caret.at).box
	const gap = noteIcon/2.0 + 4
	y := float64(line.Y0+line.Y1) / 2
	left := within(at(float64(line.X0)-gap, y), a.pageMetrics[page].bounds)
	right := within(at(float64(line.X1)+gap, y), a.pageMetrics[page].bounds)
	if a.textIn(page, left) && !a.textIn(page, right) {
		return page, right, true
	}
	return page, left, true
}

// textIn reports whether any line of page's text is in r.
func (a *App) textIn(page int, r mupdf.Rect) bool {
	return slices.ContainsFunc(a.caretPage(page).lines, func(line caretLine) bool {
		b := line.box
		return b.X0 < r.X1 && r.X0 < b.X1 && b.Y0 < r.Y1 && r.Y0 < b.Y1
	})
}

// noteMark is where the mark that annot has a note goes on its page: on the
// icon of a note of its own, or at the end of what it marks.
func (a *App) noteMark(annot *mupdf.Annotation) (mupdf.Rect, bool) {
	size := float32(a.style(config.ElementNoteMark).Width.V)
	var x, y float32
	switch {
	case annot.Hidden:
		return mupdf.Rect{}, false
	case annot.Kind == mupdf.AnnotationNote:
		x, y = (annot.Bounds.X0+annot.Bounds.X1)/2, (annot.Bounds.Y0+annot.Bounds.Y1)/2
	case annot.Note != "" && len(annot.Quads) > 0:
		end := annot.Quads[len(annot.Quads)-1].Bounds()
		size *= 0.7
		x, y = end.X1, end.Y0
	default:
		return mupdf.Rect{}, false
	}
	return mupdf.Rect{X0: x - size/2, Y0: y - size/2, X1: x + size/2, Y1: y + size/2}, true
}

// annotationAt reports whether point is on annot or its note's mark.
func (a *App) annotationAt(annot *mupdf.Annotation, point mupdf.Point) bool {
	if annot.Contains(point) {
		return true
	}
	mark, ok := a.noteMark(annot)
	return ok && mark.Contains(point)
}

// drawNoteMarks draws the marks of page's notes, whose own icons are left
// out of its tiles.
func (a *App) drawNoteMarks(renderer *sdl.Renderer, page int, x, y float64) {
	if a.overview != nil || len(a.annots.pages[page]) == 0 {
		return
	}
	st := a.style(config.ElementNoteMark)
	annots := a.annots.pages[page]
	for i := range annots {
		if mark, ok := a.noteMark(&annots[i]); ok {
			minX, minY, maxX, maxY := a.quadScreenBounds(boxQuad(mark), page, x, y)
			a.drawBox(renderer, st, sdl.FRect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)})
		}
	}
}

// editAnnotationNote asks for the note of an annotation, over the list open
// if over.
func (a *App) editAnnotationNote(t annotationTarget, over bool) {
	a.askNote(t.Note, over, func(note string) error {
		if err := a.doc.EditAnnotation(t.page, t.ID, mupdf.AnnotationEdit{Note: &note}); err != nil {
			return err
		}
		a.pageEdited(t.page)
		return nil
	})
}

// box is what an annotation's note is shown by: the first line it marks, or
// all of it.
func (t *annotationTarget) box() mupdf.Rect {
	if len(t.Quads) > 0 {
		return t.Quads[0].Bounds()
	}
	return t.Bounds
}

func pageBox(page int, b mupdf.Rect) config.UIBox {
	return config.UIBox{Page: page + 1, X: float64(b.X0), Y: float64(b.Y0), W: float64(b.X1 - b.X0), H: float64(b.Y1 - b.Y0)}
}

// askNote asks for a note in a prompt, starting from the one there is,
// over the list open if over. save has what was typed, if it changed.
func (a *App) askNote(note string, over bool, save func(string) error) {
	a.closeNotePreview()
	if !over {
		a.closeAllUI()
	}
	a.ask(promptState{name: "note", label: "Note", lines: true, answer: func(typed string) {
		typed = strings.TrimSpace(typed)
		if typed == strings.TrimSpace(note) {
			return
		}
		if err := save(typed); err != nil {
			a.message = err.Error()
			return
		}
		a.message = boolWord(typed == "", "note cleared", "noted")
	}}, note)
}

// Resting the pointer on an annotation with a note shows it, as resting it on
// a link previews the link's destination, and so does going to it, until the
// view or cursor moves on.

type notePreview struct {
	target  annotationTarget
	since   time.Time
	view    *uiView // the panel, once shown
	visited bool    // shown by going to it, with the cursor at caret
	caret   caretPos
}

// previewVisited shows the note of the annotation just gone to.
func (a *App) previewVisited() {
	a.closeNotePreview()
	if !a.config.NotePreview || a.activeModalUIView() != nil {
		return
	}
	a.notePreview = &notePreview{target: a.annots.visited, visited: true}
	if a.caret != nil {
		a.notePreview.caret = a.caret.at
	}
	a.showNotePreview()
}

// closeVisitedNote closes the note shown by going to it, reporting whether
// there was one.
func (a *App) closeVisitedNote() bool {
	if a.notePreview == nil || !a.notePreview.visited {
		return false
	}
	a.closeNotePreview()
	a.pendingRedraw = true
	return true
}

// leftVisited reports whether the reader has moved on from the note shown.
func (a *App) leftVisited() bool {
	p := a.notePreview
	return a.annots.visitedAt != a.currentJumpPosition() || a.activeModalUIView() != nil || a.selection.active ||
		a.caret != nil && a.caret.at != p.caret
}

// hoverNote starts or ends a preview as the pointer moves to x, y in the
// window, over a link or a panel or not.
func (a *App) hoverNote(x, y float32, covered bool) {
	var target annotationTarget
	over := false
	if !covered && a.config.NotePreview && a.doc != nil && a.overview == nil && !a.selection.active {
		if page, point, ok := a.pagePointAtScreen(float64(x), float64(y)); ok {
			// Those of a page not read yet come as it is rendered.
			target, over = topmostAnnotation(page, a.annots.pages[page], func(annot *mupdf.Annotation) bool {
				return annot.Note != "" && a.annotationAt(annot, point)
			})
		}
	}
	switch {
	case !over && a.notePreview != nil && a.notePreview.visited: // stays until the reader moves on
	case !over:
		a.closeNotePreview()
	case a.notePreview == nil || a.notePreview.target.page != target.page || a.notePreview.target.ID != target.ID:
		a.closeNotePreview()
		a.notePreview = &notePreview{target: target, since: time.Now()}
		a.wakeAfter(a.linkPreviewDelay())
	}
}

func (a *App) closeNotePreview() {
	if p := a.notePreview; p != nil && p.view != nil {
		a.closeUIView(p.view, false)
	}
	a.notePreview = nil
}

// notePreviewDeadline is when a pending preview appears, or zero.
func (a *App) notePreviewDeadline() time.Time {
	if p := a.notePreview; p != nil && p.view == nil {
		return p.since.Add(a.linkPreviewDelay())
	}
	return time.Time{}
}

// revealNotePreview shows a pending preview once it is due.
func (a *App) revealNotePreview() {
	if p := a.notePreview; p != nil && p.visited && a.leftVisited() {
		a.closeNotePreview()
		a.pendingRedraw = true
	}
	if at := a.notePreviewDeadline(); at.IsZero() || time.Now().Before(at) || a.activeModalUIView() != nil {
		return
	}
	a.showNotePreview()
}

func (a *App) showNotePreview() {
	t := a.notePreview.target
	st := a.style(config.ElementLinkPreview)
	color := config.Color{RGB: a.palette().Foreground, Alpha: 1}
	opts := config.TextOptions{Width: noteWidth, Wrap: true}
	laid := a.canvasTextLines(a.fontFace, t.Note, opts)
	scale := float64(a.px(1))
	const pad = 10
	end := t.box()
	if n := len(t.Quads); n > 0 {
		end = t.Quads[n-1].Bounds() // below all it marks, by its mark
	}
	view := &uiView{}
	view.id, view.owner, view.headless, view.element = "core:note-preview", "core", true, config.ElementLinkPreview
	view.place = viewPlacement{
		width:  config.UISize{Value: float64(laid.width)/scale + 2*pad + 1},
		height: config.UISize{Value: float64(len(laid.lines)*faceLineHeight(a.fontFace))/scale + 2*pad + st.Padding.V.Top},
	}.belowBox(pageBox(t.page, end))
	view.drawBody = func(a *App, c *elementCanvas, _ config.DrawState) (bool, error) {
		c.Text(pad, pad, t.Note, color, opts)
		return false, nil
	}
	a.notePreview.view = view
	a.showUIView(view)
}

// drawAnnotationOutline outlines the annotation the list has selected.
func (a *App) drawAnnotationOutline(renderer *sdl.Renderer, page int, x, y float64) {
	if t := a.listedAnnotation; t != nil && t.page == page {
		minX, minY, maxX, maxY := a.quadScreenBounds(boxQuad(t.Bounds), page, x, y)
		w := float64(a.px(2))
		clr := rgb(a.palette().Accent)
		for _, r := range [4][4]float64{
			{minX - w, minY - w, maxX - minX + 2*w, w}, {minX - w, maxY, maxX - minX + 2*w, w},
			{minX - w, minY, w, maxY - minY}, {maxX, minY, w, maxY - minY},
		} {
			_ = fillRect(renderer, sdl.FRect{X: float32(r[0]), Y: float32(r[1]), W: float32(r[2]), H: float32(r[3])}, clr)
		}
	}
}
