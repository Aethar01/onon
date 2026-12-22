package viewer

import (
	"strings"
	"time"

	"onon/internal/config"
	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// A note is an annotation's text, typed in a box beside it. Closing the box
// keeps it, so none is lost, and undo takes it back.

const (
	noteViewID = "note"
	noteField  = "note"
	noteLines  = 6
	noteWidth  = 380 // logical pixels
	noteIcon   = 18  // the side of a note's icon, in points
)

type noteEditor struct {
	view *uiView
	text string // as it was
	save func(a *App, text string) error
}

// annotate runs the annotate action: it opens a note on the selection, which
// it highlights, or on the annotation at the cursor or pointer, or else a new
// note there.
func (a *App) annotate() {
	if a.overview != nil || !a.canAnnotate() {
		return
	}
	a.refreshStaleSelection()
	if !a.selection.empty() {
		if palette, ok := a.markReady(); ok {
			parts := a.selection.parts
			a.openNote(parts[0].page, parts[0].quads[0].Bounds(), "Note", "", false, func(a *App, text string) error {
				if err := a.markParts(mupdf.AnnotationHighlight, parts, palette, text); err != nil {
					return err
				}
				a.selectionMarked()
				return nil
			})
		}
		return
	}
	if target, ok := a.annotationHere(); ok {
		a.editAnnotationNote(target, false)
		return
	}
	palette := a.annotationPalette()
	page, at, ok := a.newNotePlace()
	switch {
	case !ok:
		a.message = "point at a page to put a note on it"
	case len(palette) == 0:
		a.message = "annotation_colors has no valid colours"
	default:
		color := palette[clampInt(a.highlightColor, 0, len(palette)-1)]
		a.openNote(page, at, "Note", "", false, func(a *App, text string) error {
			if _, err := a.doc.AddAnnotation(page, mupdf.AnnotationNote, []mupdf.Quad{boxQuad(at)}, color, text); err != nil {
				return err
			}
			a.pageEdited(page)
			return nil
		})
	}
}

// newNotePlace is where a new note's icon goes: in the margin beside the
// cursor's line, or at the pointer, kept on the page.
func (a *App) newNotePlace() (int, mupdf.Rect, bool) {
	var page int
	var x, y float64
	if a.caret != nil {
		line := a.lineAt(a.caret.at).box
		page = a.caret.at.page
		x, y = float64(line.X0)-noteIcon-6, float64(line.Y0+line.Y1-noteIcon)/2
	} else {
		var point mupdf.Point
		var ok bool
		if page, point, ok = a.pagePointAtScreen(float64(a.pointer.X), float64(a.pointer.Y)); !ok {
			return 0, mupdf.Rect{}, false
		}
		x, y = point.X, point.Y
	}
	b := a.pageMetrics[page].bounds
	x = max(float64(b.X0), min(x, float64(b.X1)-noteIcon))
	y = max(float64(b.Y0), min(y, float64(b.Y1)-noteIcon))
	return page, mupdf.Rect{X0: float32(x), Y0: float32(y), X1: float32(x + noteIcon), Y1: float32(y + noteIcon)}, true
}

// editAnnotationNote opens the note of an annotation, over the menu open if
// over.
func (a *App) editAnnotationNote(t annotationTarget, over bool) {
	a.openNote(t.page, t.box(), t.title(), t.Note, over, func(a *App, text string) error {
		if err := a.doc.EditAnnotation(t.page, t.ID, nil, &text); err != nil {
			return err
		}
		a.pageEdited(t.page)
		return nil
	})
}

// box is what an annotation's note sits against: the first line it marks, or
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

// openNote opens a note to type text in, beside a box on page. save has the
// text once it is closed, if it was changed.
func (a *App) openNote(page int, box mupdf.Rect, title, text string, over bool, save func(*App, string) error) {
	a.closeNotePreview()
	if !over {
		a.closeAllUI()
	}
	view := &uiView{}
	view.id, view.owner, view.title, view.modal, view.stack, view.element = noteViewID, "core", title, true, over, config.ElementPanel
	pad := a.style(config.ElementPanel).Padding.V
	input := a.style(config.ElementInputFocused)
	inputPad := input.Padding.V
	below := max(pad.Bottom, 8)
	scale := float64(a.px(1))
	height := float64(a.uiViewHeadHeight(view))/scale + below
	if face := a.styleFace(&input); face != nil {
		height += float64(noteLines*faceLineHeight(face))/scale + inputPad.Top + inputPad.Bottom
	}
	view.place = viewPlacement{width: config.UISize{Value: noteWidth}, height: config.UISize{Value: height}}.belowBox(pageBox(page, box))
	view.drawBody = func(a *App, c *elementCanvas, state config.DrawState) (bool, error) {
		side := max(pad.Left, 8)
		c.Input(noteField, side, 0, state.W-side-max(pad.Right, 8), config.InputOptions{Lines: noteLines})
		return false, nil
	}
	f := view.field(noteField)
	f.lines = noteLines
	f.input.Set(text)
	view.focus = noteField
	a.note = &noteEditor{view: view, text: text, save: save}
	view.onSubmit = func(a *App, _, _ string) { a.keepNote() }
	view.onAction = func(a *App, _ *uiView, action string) bool {
		switch action {
		case "close":
			a.keepNote()
		case "save": // with the note
			if a.keepNote() {
				return false
			}
		default:
			return false
		}
		return true
	}
	view.onClose = func(a *App) {
		if text := strings.TrimSpace(f.input.Value); !a.keepNote() && a.SetClipboard(text) == nil {
			a.message += "; the note is in the clipboard"
			a.note = nil
		}
	}
	a.showUIView(view)
	a.syncTextInput()
}

// keepNote closes the note being typed, keeping what was, and reports false,
// leaving it open, if it cannot be kept.
func (a *App) keepNote() bool {
	n := a.note
	if n == nil {
		return true
	}
	text := strings.TrimSpace(n.view.field(noteField).input.Value)
	if text != strings.TrimSpace(n.text) {
		if err := n.save(a, text); err != nil {
			a.message = err.Error()
			return false
		}
		a.message = boolWord(text == "", "note cleared", "noted")
	}
	a.note = nil
	a.closeUIView(n.view, false)
	return true
}

// Resting the pointer on an annotation with a note shows it, as resting it on
// a link previews the link's destination.

type notePreview struct {
	target annotationTarget
	since  time.Time
	view   *uiView // the panel, once shown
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
				return annot.Note != "" && annot.Contains(point)
			})
		}
	}
	switch {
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
	if at := a.notePreviewDeadline(); at.IsZero() || time.Now().Before(at) || a.activeModalUIView() != nil {
		return
	}
	t := a.notePreview.target
	st := a.style(config.ElementLinkPreview)
	color := config.Color{RGB: a.palette().Foreground, Alpha: 1}
	opts := config.TextOptions{Width: noteWidth, Wrap: true}
	laid := a.canvasTextLines(a.fontFace, t.Note, opts)
	scale := float64(a.px(1))
	const pad = 10
	view := &uiView{}
	view.id, view.owner, view.headless, view.element = "core:note-preview", "core", true, config.ElementLinkPreview
	view.place = viewPlacement{
		width:  config.UISize{Value: float64(laid.width)/scale + 2*pad + 1},
		height: config.UISize{Value: float64(len(laid.lines)*faceLineHeight(a.fontFace))/scale + 2*pad + st.Padding.V.Top},
	}.belowBox(pageBox(t.page, t.box()))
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
			_ = a.fillRect(renderer, sdl.FRect{X: float32(r[0]), Y: float32(r[1]), W: float32(r[2]), H: float32(r[3])}, clr)
		}
	}
}
