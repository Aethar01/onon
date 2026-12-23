package viewer

import (
	"maps"
	"strings"
	"time"

	"onon/internal/config"
	"onon/internal/mupdf"
)

const annotationListID = "annotations"

// showAnnotations lists the document's annotations; choosing one goes to it.
// In the list, annotate and highlight_selection change the one selected, or
// its note, and delete_annotation deletes it.
func (a *App) showAnnotations() {
	a.withAllAnnotations(func(a *App) {
		all := a.allAnnotations()
		if len(all) == 0 {
			a.message = "no annotations in this document"
			return
		}
		a.readMarkedText(all, annotationsWait/2)
		selected := 0
		for i, t := range all {
			if t.page <= a.page {
				selected = i // the last on the page shown, or before it
			}
		}
		for selected > 0 && all[selected-1].page == a.page {
			selected--
		}
		if here, ok := a.annotationHere(); ok {
			for i, t := range all {
				if t.page == here.page && t.ID == here.ID {
					selected = i
				}
			}
		}
		a.showRowList(annotationListID, "Annotations", a.annotationRows(all), 80, 40, func(view *uiView) {
			view.selected = selected
			preview := a.previewDocument(view, func(a *App, row uiRow) { a.previewAnnotation(view, row) })
			view.onClose = func(a *App) {
				a.listedAnnotation = nil
				a.stopMarkedText()
				preview.restore(a)
			}
			view.onSelect = func(a *App, row uiRow) {
				a.closeUIView(view, true)
				if t, ok := row.annotation(); ok {
					a.focusAnnotation(t)
				}
			}
			view.onAction = (*App).runAnnotationListAction
		})
	})
}

// annotation is the annotation a row of the list is for.
func (r *uiRow) annotation() (annotationTarget, bool) {
	t, ok := r.lua.(annotationTarget)
	return t, ok
}

func (a *App) runAnnotationListAction(view *uiView, action string) bool {
	var run func(annotationTarget)
	switch action {
	case "annotate":
		run = func(t annotationTarget) { a.pickAnnotation(&t, true) }
	case "delete_annotation":
		run = a.deleteAnnotation
	case "highlight_selection":
		run = func(t annotationTarget) { a.annotateAs(a.styleMark("highlight"), &t, true) }
	default:
		return false
	}
	for _, row := range view.visibleRows() {
		if t, ok := row.annotation(); ok && row.index == view.selected {
			run(t)
		}
	}
	return true
}

// annotationRows are the rows of the list: each with its colour, the text it
// marks, and its note.
func (a *App) annotationRows(all []annotationTarget) []uiRow {
	rows := make([]uiRow, len(all))
	for i, t := range all {
		text, note := a.annots.marked[[2]int{t.page, t.ID}], strings.Join(strings.Fields(t.Note), " ")
		row := uiRow{index: i, key: "p. " + a.pageLabel(t.page), text: text, secondary: note, value: note, lua: t}
		switch {
		case text == "" && note != "":
			row.text, row.secondary = note, ""
		case text == "":
			row.text = t.title()
		}
		if t.HasColor {
			row.swatch = &config.Color{RGB: t.Color, Alpha: 1}
		}
		rows[i] = row
	}
	return rows
}

// refreshAnnotationList shows the annotations as they are now in the list, if
// it is open.
func (a *App) refreshAnnotationList() {
	view := a.views.views[annotationListID]
	if view == nil || !view.visible {
		return
	}
	all := a.allAnnotations()
	if len(all) == 0 {
		a.closeUIView(view, true)
		return
	}
	a.readMarkedText(all, 0)
	a.setUIViewRows(view, a.annotationRows(all))
	if t := a.listedAnnotation; t != nil {
		a.listedAnnotation = nil
		for _, now := range all {
			if now.page == t.page && now.ID == t.ID {
				a.listedAnnotation = &now
			}
		}
	}
	a.pendingRedraw = true
}

// previewAnnotation shows a row's annotation, outlined, clear of the list.
func (a *App) previewAnnotation(view *uiView, row uiRow) {
	t, ok := row.annotation()
	if !ok {
		return
	}
	a.listedAnnotation = &t
	a.centreAnnotation(t)
	a.scrollClearOf(view)
}

// scrollClearOf scrolls what is in the middle of the view to the middle of
// the larger part of it that a menu leaves, above it or below it.
func (a *App) scrollClearOf(view *uiView) {
	rect, _ := view.frameGeometry(a)
	_, viewportH := a.viewportSize()
	h := float64(viewportH)
	top := float64(rect.Y - a.documentRect().Y)
	bottom := top + float64(rect.H)
	middle := top / 2
	if h-bottom > top {
		middle = (bottom + h) / 2
	}
	a.scrollBy(0, h/2-middle)
}

// markedTextLoader reads the text annotations mark, which takes reading the
// text of their pages, a page at a time.
type markedTextLoader struct {
	workerLifecycle
	updates chan map[[2]int]string
}

func (l *markedTextLoader) run(doc *mupdf.Document, pages []int, byPage map[int][]mupdf.Annotation) {
	defer close(l.done)
	defer close(l.updates)
	for _, page := range pages {
		if !sendWorkerUpdate(&l.workerLifecycle, l.updates, markedTexts(doc, page, byPage[page])) {
			return
		}
	}
}

// markedTexts is the text each of page's annotations marks.
func markedTexts(doc *mupdf.Document, page int, annots []mupdf.Annotation) map[[2]int]string {
	texts := map[[2]int]string{}
	chars, _ := doc.Characters(page) // without its text they show their notes alone
	for _, annot := range annots {
		var text strings.Builder
		boxes := make([]mupdf.Rect, len(annot.Quads))
		for i, q := range annot.Quads {
			boxes[i] = q.Bounds()
		}
		line := int32(-1)
		for _, ch := range chars {
			middle := quadEdge(ch.Quad(), 0.5)
			for _, box := range boxes {
				if box.Contains(middle) {
					if ch.Line != line && line >= 0 {
						text.WriteByte(' ')
					}
					line = ch.Line
					text.WriteRune(ch.Rune)
					break
				}
			}
		}
		texts[[2]int{page, annot.ID}] = strings.Join(strings.Fields(text.String()), " ")
	}
	return texts
}

// readMarkedText starts reading the text all mark, where it is not known, and
// waits up to wait for it; the rest comes to the list as it is read.
func (a *App) readMarkedText(all []annotationTarget, wait time.Duration) {
	byPage := map[int][]mupdf.Annotation{}
	var pages []int
	for _, t := range all {
		if _, known := a.annots.marked[[2]int{t.page, t.ID}]; known || len(t.Quads) == 0 {
			continue
		}
		if len(byPage[t.page]) == 0 {
			pages = append(pages, t.page)
		}
		byPage[t.page] = append(byPage[t.page], t.Annotation)
	}
	if len(pages) == 0 {
		return
	}
	a.stopMarkedText()
	l := &markedTextLoader{workerLifecycle: newWorkerLifecycle(a.wakeLoop), updates: make(chan map[[2]int]string, 16)}
	a.annots.markedLoader = l
	go l.run(a.doc, pages, byPage)
	if wait <= 0 {
		return
	}
	for deadline := time.After(wait); ; {
		select {
		case texts, ok := <-l.updates:
			if a.storeMarkedText(texts, ok); !ok {
				return
			}
		case <-deadline:
			return
		}
	}
}

func (a *App) storeMarkedText(texts map[[2]int]string, more bool) {
	if a.annots.marked == nil {
		a.annots.marked = map[[2]int]string{}
	}
	maps.Copy(a.annots.marked, texts)
	if !more {
		a.annots.markedLoader = nil
	}
}

func (a *App) pollMarkedText() {
	read := false
	for l := a.annots.markedLoader; l != nil; l = a.annots.markedLoader {
		select {
		case texts, ok := <-l.updates:
			a.storeMarkedText(texts, ok)
			read = true
			continue
		default:
		}
		break
	}
	if view := a.views.views[annotationListID]; read && view != nil && view.visible {
		a.setUIViewRows(view, a.annotationRows(a.allAnnotations()))
		a.pendingRedraw = true
	}
}

func (a *App) stopMarkedText() {
	if l := a.annots.markedLoader; l != nil {
		l.Close()
		a.annots.markedLoader = nil
	}
}
