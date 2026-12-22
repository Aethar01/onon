package viewer

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// Annotations are the document's own, in the PDF, whichever app made them.
// Those of the pages shown are read as the pages are, and the rest once
// something, such as the list of them, needs them all.

type annotationTarget struct {
	page int
	mupdf.Annotation
}

// annotationIndex is what has been read of a document's annotations.
type annotationIndex struct {
	pages    map[int][]mupdf.Annotation
	complete bool // a page not in pages has none
	loader   *annotationLoader
	// then waits for loader to have read them all.
	then func(*App)
	// marked is the text each marks, by page and ID, for the list.
	marked       map[[2]int]string
	markedLoader *markedTextLoader
	// fresh are highlights just made, drawn until their page is rendered
	// again with them.
	fresh map[int][]freshHighlight
	// visited is the one last gone to, while the view is where that left it.
	visited    annotationTarget
	hasVisited bool
	visitedAt  jumpPosition
}

type freshHighlight struct {
	quads []mupdf.Quad
	color [3]uint8
}

// annotationsWait is how long the window may wait for every page's
// annotations, so that they come at once unless the document is very long.
const annotationsWait = 100 * time.Millisecond

type annotationLoader struct {
	workerLifecycle
	found chan map[int][]mupdf.Annotation
}

func (l *annotationLoader) run(doc *mupdf.Document, pages int) {
	defer close(l.done)
	found := map[int][]mupdf.Annotation{}
	for page := range pages {
		select {
		case <-l.closing:
			return
		default:
		}
		if annots, err := doc.Annotations(page); err == nil && len(annots) > 0 {
			found[page] = annots
		}
	}
	sendWorkerUpdate(&l.workerLifecycle, l.found, found)
}

// closeAnnotations forgets a document's annotations as it closes.
func (a *App) closeAnnotations() {
	if l := a.annots.loader; l != nil {
		l.Close()
	}
	a.stopMarkedText()
	a.annots = annotationIndex{}
}

// annotationsOn returns page's annotations, reading them if need be.
func (a *App) annotationsOn(page int) []mupdf.Annotation {
	if annots, ok := a.annots.pages[page]; ok || a.annots.complete || a.doc == nil {
		return annots
	}
	annots, err := a.doc.Annotations(page)
	if err != nil {
		a.logf("read annotations page=%d err=%v", page+1, err)
	}
	a.storeAnnotations(page, annots)
	return annots
}

// storeAnnotations keeps page's annotations unless they are known, as those
// read since the last edit are the newer.
func (a *App) storeAnnotations(page int, annots []mupdf.Annotation) {
	if _, known := a.annots.pages[page]; known {
		return
	}
	if a.annots.pages == nil {
		a.annots.pages = map[int][]mupdf.Annotation{}
	}
	a.annots.pages[page] = annots
}

// annotationsChanged reads page's annotations again after an edit, or those
// of every page known when the page is below zero.
func (a *App) annotationsChanged(page int) {
	pages := []int{page}
	if page < 0 {
		pages = pages[:0]
		for p := range a.annots.pages {
			pages = append(pages, p)
		}
	}
	for _, p := range pages {
		delete(a.annots.pages, p)
		// Those named by their place on the page may have moved up it.
		maps.DeleteFunc(a.annots.marked, func(key [2]int, _ string) bool { return key[0] == p && key[1] < 0 })
		if a.doc == nil {
			continue
		}
		annots, err := a.doc.Annotations(p)
		if err != nil {
			a.logf("read annotations page=%d err=%v", p+1, err)
		}
		a.storeAnnotations(p, annots)
	}
	a.refreshAnnotationList()
	if a.runtime != nil && a.runtime.HasPluginEventSubscribers("annotations_changed") {
		a.emitPluginEvent("annotations_changed", map[string]any{"page": max(0, page+1)})
	}
}

// withAllAnnotations runs run once every page's annotations have been read:
// at once, or in a very long document when a worker is done with them.
func (a *App) withAllAnnotations(run func(*App)) {
	if !a.canAnnotate() {
		return
	}
	if a.annots.complete {
		run(a)
		return
	}
	a.annots.then = run
	if a.annots.loader == nil {
		l := &annotationLoader{workerLifecycle: newWorkerLifecycle(a.wakeLoop), found: make(chan map[int][]mupdf.Annotation, 1)}
		a.annots.loader = l
		go l.run(a.doc, a.pageCount)
		select {
		case found := <-l.found:
			a.acceptAnnotations(found)
			return
		case <-time.After(annotationsWait):
		}
	}
	a.message = "reading annotations…"
}

func (a *App) pollAnnotations() {
	if l := a.annots.loader; l != nil {
		select {
		case found := <-l.found:
			a.message = ""
			a.acceptAnnotations(found)
			a.pendingRedraw = true
		default:
		}
	}
	a.pollMarkedText()
}

func (a *App) acceptAnnotations(found map[int][]mupdf.Annotation) {
	for page, annots := range found {
		a.storeAnnotations(page, annots)
	}
	a.annots.complete, a.annots.loader = true, nil
	if then := a.annots.then; then != nil {
		a.annots.then = nil
		then(a)
	}
}

// canAnnotate reports whether the document takes annotations, saying so if
// it does not.
func (a *App) canAnnotate() bool {
	switch {
	case a.doc == nil:
		a.message = "no document open"
	case !a.doc.IsPDF():
		a.message = "only PDF documents can be annotated"
	default:
		return true
	}
	return false
}

// at is where on its page an annotation starts.
func (t *annotationTarget) at() mupdf.Point {
	if len(t.Quads) > 0 {
		return quadEdge(t.Quads[0], 0.01)
	}
	return mupdf.Point{X: float64(t.Bounds.X0), Y: float64(t.Bounds.Y0)}
}

// allAnnotations are the document's annotations, which must all have been
// read, down each page in turn.
func (a *App) allAnnotations() []annotationTarget {
	var all []annotationTarget
	for page, annots := range a.annots.pages {
		for _, annot := range annots {
			all = append(all, annotationTarget{page, annot})
		}
	}
	sortAnnotations(all)
	return all
}

// sortAnnotations puts annotations in the order they come down each page.
func sortAnnotations(all []annotationTarget) {
	slices.SortFunc(all, func(s, t annotationTarget) int {
		p, q := s.at(), t.at()
		return cmp.Or(cmp.Compare(s.page, t.page), cmp.Compare(p.Y, q.Y), cmp.Compare(p.X, q.X), cmp.Compare(s.ID, t.ID))
	})
}

// annotationAtScreen returns the annotation under a screen point, if any.
func (a *App) annotationAtScreen(sx, sy float64) (annotationTarget, bool) {
	if a.doc == nil || a.overview != nil {
		return annotationTarget{}, false
	}
	page, point, ok := a.pagePointAtScreen(sx, sy)
	if !ok {
		return annotationTarget{}, false
	}
	return topmostAnnotation(page, a.annotationsOn(page), func(annot *mupdf.Annotation) bool { return annot.Contains(point) })
}

func topmostAnnotation(page int, annots []mupdf.Annotation, on func(*mupdf.Annotation) bool) (annotationTarget, bool) {
	for i := len(annots) - 1; i >= 0; i-- {
		if on(&annots[i]) {
			return annotationTarget{page, annots[i]}, true
		}
	}
	return annotationTarget{}, false
}

// noteMargin is how far from a line, in points, the icon of a note about it
// may be.
const noteMargin = 40

// annotationHere returns the annotation actions are for: the one the cursor
// is on, or whose icon is beside its line, or without a cursor the one under
// the pointer.
func (a *App) annotationHere() (annotationTarget, bool) {
	if a.caret == nil {
		return a.annotationAtScreen(float64(a.pointer.X), float64(a.pointer.Y))
	}
	at := a.caret.at
	annots, point := a.annotationsOn(at.page), quadEdge(a.charAt(at).Quad, 0.5)
	if target, ok := topmostAnnotation(at.page, annots, func(annot *mupdf.Annotation) bool { return annot.Contains(point) }); ok {
		return target, true
	}
	line := a.lineAt(at).box
	return topmostAnnotation(at.page, annots, func(annot *mupdf.Annotation) bool {
		b := annot.Bounds
		return annot.Kind == mupdf.AnnotationNote && point.Y >= float64(b.Y0) && point.Y <= float64(b.Y1) &&
			b.X1 >= line.X0-noteMargin && b.X0 <= line.X1+noteMargin
	})
}

// deleteAnnotationHere removes the annotation at the cursor or pointer.
func (a *App) deleteAnnotationHere() {
	target, ok := a.annotationHere()
	if !ok {
		a.message = "no annotation under the " + boolWord(a.caret != nil, "cursor", "pointer")
		return
	}
	a.deleteAnnotation(target)
}

func (a *App) deleteAnnotation(target annotationTarget) {
	if a.editPage(target.page, func() error { return a.doc.DeleteAnnotation(target.page, target.ID) }) {
		a.message = "deleted " + target.kindName()
	}
}

// kindName is what an annotation is called in messages.
func (t *annotationTarget) kindName() string {
	switch t.Kind {
	case mupdf.AnnotationNote:
		return "note"
	case mupdf.AnnotationStrikeOut:
		return "strikeout"
	}
	return strings.ToLower(t.Type)
}

// editPage applies an edit to page, then re-renders it and marks the
// document unsaved, reporting whether it was made.
func (a *App) editPage(page int, edit func() error) bool {
	if err := edit(); err != nil {
		a.message = err.Error()
		return false
	}
	a.pageEdited(page)
	return true
}

// openAnnotationMenu offers actions for the annotation under a right click,
// reporting whether there was one.
func (a *App) openAnnotationMenu(e *sdl.MouseButtonEvent) bool {
	target, ok := a.annotationAtScreen(float64(e.X), float64(e.Y))
	if !ok {
		return false
	}
	rows := []uiRow{
		{index: 0, text: boolWord(target.Note == "", "Add a note…", "Edit note…"), value: "note"},
		{index: 1, text: "Change colour…", value: "colour"},
		{index: 2, text: "Delete", value: "delete"},
	}
	a.showRowList("annotation-menu", target.title(), rows, 25, 20, func(view *uiView) {
		view.place = view.place.atPointer(a.windowPoint(e.X, e.Y))
		view.searchable = false
		view.onSelect = func(a *App, row uiRow) {
			switch row.value {
			case "note":
				a.closeUIView(view, false)
				a.editAnnotationNote(target, false)
			case "delete":
				a.closeUIView(view, false)
				a.deleteAnnotation(target)
			case "colour":
				a.recolourAnnotation(target, a.closeAllUI)
			}
		}
	})
	return true
}

// title is what an annotation's menu and note are headed: whose it is, if it
// says, or else its kind.
func (t *annotationTarget) title() string {
	kind := t.kindName()
	return cmp.Or(t.Author, strings.ToUpper(kind[:min(1, len(kind))])+kind[min(1, len(kind)):], "Annotation")
}

// recolourAnnotation offers the colours for target over the menu open, done
// closing what it should once one is chosen.
func (a *App) recolourAnnotation(target annotationTarget, done func()) {
	palette := a.annotationPalette()
	a.pickColor("Annotation colour", palette, nil, true, func(i int) {
		done()
		if a.editPage(target.page, func() error { return a.doc.EditAnnotation(target.page, target.ID, &palette[i], nil) }) {
			a.highlightColor = i
		}
	})
}

// visitAnnotation goes to the next annotation, or with step -1 the one
// before: from the cursor, which it takes there, or from the one last gone
// to, or else from the middle of the view.
func (a *App) visitAnnotation(step int) {
	if a.overview != nil {
		return
	}
	a.withAllAnnotations(func(a *App) {
		all := a.allAnnotations()
		if len(all) == 0 {
			a.message = "no annotations in this document"
			return
		}
		i := a.annotationFrom(all, step)
		if i < 0 || i >= len(all) {
			a.message = boolWord(step > 0, "no annotations further on", "no annotations further back")
			return
		}
		a.focusAnnotation(all[i])
		a.message = fmt.Sprintf("%d/%d", i+1, len(all))
		if note := firstLine(all[i].Note); note != "" {
			a.message += "  " + note
		}
	})
}

// annotationFrom is the index in all of the annotation step from where the
// reader is, which may be past either end.
func (a *App) annotationFrom(all []annotationTarget, step int) int {
	if a.annots.hasVisited && a.annots.visitedAt == a.currentJumpPosition() {
		for i, t := range all {
			if t.page == a.annots.visited.page && t.ID == a.annots.visited.ID && (a.caret == nil || a.caretAt(t) == a.caret.at) {
				return i + step
			}
		}
	}
	page, y := a.page, 0.0
	if a.caret != nil {
		page, y = a.caret.at.page, quadEdge(a.charAt(a.caret.at).Quad, 0.5).Y
	} else {
		viewportW, viewportH := a.viewportSize()
		ox, oy := a.viewportOrigin()
		if p, point, ok := a.pagePointAtScreen(ox+float64(viewportW)/2, oy+float64(viewportH)/2); ok {
			page, y = p, point.Y
		}
	}
	// The first past there, y being taken as before what starts level with it.
	after := len(all)
	for i, t := range all {
		if t.page > page || t.page == page && float64(t.Bounds.Y1) > y {
			after = i
			break
		}
	}
	if step > 0 {
		if here, ok := a.annotationHere(); ok && a.caret != nil {
			for after < len(all) && all[after].page == here.page && all[after].ID == here.ID {
				after++
			}
		}
		return after
	}
	return after - 1
}

// caretAt is where the cursor goes for an annotation: the text it starts at,
// or the nearest to it.
func (a *App) caretAt(t annotationTarget) caretPos {
	at, _ := a.posNear(t.page, t.at())
	return at
}

// focusAnnotation shows an annotation in the middle of the view, with the
// cursor on it if there is one, as one jump.
func (a *App) focusAnnotation(t annotationTarget) {
	a.centreAnnotation(t)
	if a.caret != nil {
		if at := a.caretAt(t); at.char >= 0 {
			a.placeCaret(at)
		}
	}
	a.annots.visited, a.annots.hasVisited, a.annots.visitedAt = t, true, a.currentJumpPosition()
	a.pendingRedraw = true
}

func (a *App) centreAnnotation(t annotationTarget) {
	a.cancelSmoothScroll()
	a.alignPageToAnchor(t.page)
	x, y, ok := a.pageScreenOrigin(t.page)
	if !ok {
		return
	}
	minX, minY, maxX, maxY := a.quadScreenBounds(boxQuad(t.Bounds), t.page, x, y)
	viewportW, viewportH := a.viewportSize()
	// A mark longer than the view is shown from its start.
	a.scrollBy((minX+maxX)/2-float64(viewportW)/2, min(minY+maxY, 2*minY+float64(viewportH)*0.8)/2-float64(viewportH)/2)
}

func boxQuad(r mupdf.Rect) mupdf.Quad {
	x0, y0, x1, y1 := float64(r.X0), float64(r.Y0), float64(r.X1), float64(r.Y1)
	return mupdf.Quad{UL: mupdf.Point{X: x0, Y: y0}, UR: mupdf.Point{X: x1, Y: y0}, LL: mupdf.Point{X: x0, Y: y1}, LR: mupdf.Point{X: x1, Y: y1}}
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// drawFreshHighlights draws page's highlights that its tiles may lack yet.
func (a *App) drawFreshHighlights(renderer *sdl.Renderer, page int, x, y float64) {
	for _, h := range a.annots.fresh[page] {
		a.drawHighlightQuads(renderer, h.quads, page, x, y, rgb(h.color))
	}
}
