package viewer

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"onon/internal/config"
	"onon/internal/mupdf"
)

func (a *App) Metadata() (config.DocumentMetadata, error) {
	a.documentAPIMu.Lock()
	defer a.documentAPIMu.Unlock()
	if a.doc == nil {
		return config.DocumentMetadata{}, fmt.Errorf("document unavailable")
	}
	return documentMetadata(a.doc)
}

// documentMetadata, documentOutline, documentPageInfo, documentPageText
// and documentPageLinks answer plugins' calls about doc, for a tab's
// document and a background one alike; page is 0-based.
func documentMetadata(doc *mupdf.Document) (config.DocumentMetadata, error) {
	metadata, err := doc.Metadata()
	if err != nil {
		return config.DocumentMetadata{}, err
	}
	return config.DocumentMetadata{
		Format: metadata.Format, Encryption: metadata.Encryption, Title: metadata.Title, Author: metadata.Author,
		Subject: metadata.Subject, Keywords: metadata.Keywords, Creator: metadata.Creator, Producer: metadata.Producer,
		CreationDate: metadata.CreationDate, ModificationDate: metadata.ModificationDate,
	}, nil
}

func (a *App) Outline() ([]config.DocumentOutlineItem, error) {
	a.documentAPIMu.Lock()
	defer a.documentAPIMu.Unlock()
	if a.doc == nil {
		return nil, fmt.Errorf("document unavailable")
	}
	if a.outline == nil {
		outline, err := a.doc.Outline()
		if err != nil {
			return nil, err
		}
		a.outline = outline
	}
	return outlineTree(a.outline), nil
}

func documentOutline(doc *mupdf.Document) ([]config.DocumentOutlineItem, error) {
	outline, err := doc.Outline()
	if err != nil {
		return nil, err
	}
	return outlineTree(outline), nil
}

// outlineTree nests a document's outline, which MuPDF gives flat with
// each item's parent, as plugins are given it.
func outlineTree(outline []mupdf.OutlineItem) []config.DocumentOutlineItem {
	items := make([]config.DocumentOutlineItem, len(outline))
	children := make([][]int, len(outline))
	rootIndices := make([]int, 0)
	for i, item := range outline {
		items[i] = config.DocumentOutlineItem{Title: item.Title, URI: item.URI, External: item.External, Page: documentPage(item.Page), X: optionalCoordinate(item.X, item.HasX), Y: optionalCoordinate(item.Y, item.HasY)}
		parent := item.Parent
		if parent >= 0 && parent < i {
			children[parent] = append(children[parent], i)
		} else {
			rootIndices = append(rootIndices, i)
		}
	}
	var build func(int) config.DocumentOutlineItem
	build = func(index int) config.DocumentOutlineItem {
		item := items[index]
		for _, child := range children[index] {
			item.Children = append(item.Children, build(child))
		}
		return item
	}
	roots := make([]config.DocumentOutlineItem, 0, len(rootIndices))
	for _, index := range rootIndices {
		roots = append(roots, build(index))
	}
	return roots
}

func documentPageInfo(doc *mupdf.Document, page int) (config.DocumentPageInfo, error) {
	info, err := doc.PageInfo(page)
	if err != nil {
		return config.DocumentPageInfo{}, err
	}
	return pageInfoFor(page, newPageMetrics(info)), nil
}

func pageInfoFor(page int, metric pageMetrics) config.DocumentPageInfo {
	return config.DocumentPageInfo{Page: page + 1, Label: metric.label, Width: float64(metric.bounds.X1 - metric.bounds.X0), Height: float64(metric.bounds.Y1 - metric.bounds.Y0), Bounds: documentRect(metric.bounds)}
}

func pageLinks(links []mupdf.Link) []config.DocumentPageLink {
	result := make([]config.DocumentPageLink, len(links))
	for i, link := range links {
		result[i] = config.DocumentPageLink{Bounds: documentRect(link.Bounds), URI: link.URI, External: link.External, Page: documentPage(link.Page), X: optionalCoordinate(link.X, link.HasX), Y: optionalCoordinate(link.Y, link.HasY)}
	}
	return result
}

func (a *App) PageInfo(page int) (config.DocumentPageInfo, error) {
	a.documentAPIMu.Lock()
	defer a.documentAPIMu.Unlock()
	index, err := a.documentPageIndex(page)
	if err != nil {
		return config.DocumentPageInfo{}, err
	}
	metric := a.pageMetrics[index]
	if !metric.loaded {
		info, err := a.doc.PageInfo(index)
		if err != nil {
			return config.DocumentPageInfo{}, err
		}
		metric = newPageMetrics(info)
		a.pageMetrics[index] = metric
	}
	return pageInfoFor(index, metric), nil
}

// Selection reports the current text selection. It reads viewer state owned by
// the main thread, so it is exposed synchronously rather than through a
// plugin operation.
func (a *App) Selection() (config.DocumentSelection, error) {
	selection := config.DocumentSelection{Active: a.selection.active, Text: a.selectedText()}
	for _, part := range a.selection.parts {
		quads := make([]config.DocumentRect, len(part.quads))
		for i, quad := range part.quads {
			quads[i] = quadRect(quad)
		}
		selection.Pages = append(selection.Pages, config.DocumentSelectionPage{Page: part.page + 1, Quads: quads})
	}
	return selection, nil
}

// annotationTypeNames are what plugins call the kinds of annotation onon adds.
var annotationTypeNames = map[mupdf.AnnotationKind]string{
	mupdf.AnnotationHighlight: "highlight", mupdf.AnnotationUnderline: "underline", mupdf.AnnotationStrikeOut: "strikeout", mupdf.AnnotationNote: "note",
}

// documentAnnotations is annotations as plugins are given them, in reading
// order, with the text each marks.
func documentAnnotations(all []annotationTarget, texts map[[2]int]string) []config.DocumentAnnotation {
	sortAnnotations(all)
	result := make([]config.DocumentAnnotation, len(all))
	for i, t := range all {
		r := config.DocumentAnnotation{
			ID: t.ID, Page: t.page + 1, Type: cmp.Or(annotationTypeNames[t.Kind], strings.ToLower(t.Type)),
			Text: texts[[2]int{t.page, t.ID}], Note: t.Note, Author: t.Author, Bounds: documentRect(t.Bounds),
		}
		for _, quad := range t.Quads {
			r.Quads = append(r.Quads, quadRect(quad))
		}
		if t.HasColor {
			r.Color = fmt.Sprintf("#%02x%02x%02x", t.Color[0], t.Color[1], t.Color[2])
		}
		if !t.Modified.IsZero() {
			r.Modified = t.Modified.Unix()
		}
		result[i] = r
	}
	return result
}

// Annotations is a page's annotations, or with page 0 the document's. Like
// Selection it is only for the main thread, which keeps what has been read.
func (a *App) Annotations(page int) ([]config.DocumentAnnotation, error) {
	index, err := a.documentPageIndex(max(page, 1))
	if err != nil {
		return nil, err
	}
	pages := []int{index}
	if page == 0 {
		pages = pages[:0]
		for p := range a.pageCount {
			pages = append(pages, p)
		}
	}
	var all []annotationTarget
	for _, p := range pages {
		annots := a.annotationsOn(p)
		if slices.ContainsFunc(annots, func(annot mupdf.Annotation) bool {
			_, known := a.annots.marked[[2]int{p, annot.ID}]
			return !known && len(annot.Quads) > 0
		}) {
			a.storeMarkedText(markedTexts(a.doc, p, annots), true)
		}
		for _, annot := range annots {
			all = append(all, annotationTarget{p, annot})
		}
	}
	return documentAnnotations(all, a.annots.marked), nil
}

// AddAnnotation, EditAnnotation and DeleteAnnotation edit the document for
// plugins, each as one edit to undo.
func (a *App) AddAnnotation(annotation config.DocumentAnnotation, color *[3]uint8) (int, error) {
	index, err := a.annotatedPage(annotation.Page)
	if err != nil {
		return 0, err
	}
	kind, ok := annotationKinds[annotation.Type]
	style := annotation.Type
	if annotation.Type == "note" {
		kind, style, ok = mupdf.AnnotationNote, "highlight", true
	}
	if !ok {
		return 0, fmt.Errorf("unknown type %q: expected highlight, underline, strikeout or note", annotation.Type)
	}
	if color == nil {
		last := a.styleMark(style).color
		color = &last
	}
	quads := make([]mupdf.Quad, len(annotation.Quads))
	for i, r := range annotation.Quads {
		quads[i] = boxQuad(mupdf.Rect{X0: float32(r.X0), Y0: float32(r.Y0), X1: float32(r.X1), Y1: float32(r.Y1)})
	}
	return a.addAnnotation(index, kind, quads, *color, annotation.Note)
}

func (a *App) EditAnnotation(page, id int, changes config.DocumentAnnotationChanges) error {
	edit := mupdf.AnnotationEdit{Color: changes.Color, Note: changes.Note}
	if changes.Type != "" {
		var ok bool
		if edit.Kind, ok = annotationKinds[changes.Type]; !ok {
			return fmt.Errorf("unknown type %q: expected highlight, underline or strikeout", changes.Type)
		}
	}
	return a.editAnnotationByID(page, func(index int) error { return a.doc.EditAnnotation(index, id, edit) })
}

func (a *App) DeleteAnnotation(page, id int) error {
	return a.editAnnotationByID(page, func(index int) error { return a.doc.DeleteAnnotation(index, id) })
}

func (a *App) editAnnotationByID(page int, edit func(index int) error) error {
	index, err := a.annotatedPage(page)
	if err != nil {
		return err
	}
	if err := edit(index); err != nil {
		return err
	}
	a.pageEdited(index)
	return nil
}

// annotatedPage is the index of a page whose annotations can be edited.
func (a *App) annotatedPage(page int) (int, error) {
	index, err := a.documentPageIndex(page)
	if err == nil && !a.doc.IsPDF() {
		err = fmt.Errorf("only PDF documents can be annotated")
	}
	return index, err
}

// PageText is a page's text, for plugins. The tab answers it rather than
// App, so a plugin's job, which asks from another goroutine, reads the
// document it was started for; see CurrentDocumentHost.
func (t *tab) PageText(page int) (string, error) {
	t.documentAPIMu.Lock()
	defer t.documentAPIMu.Unlock()
	index, err := t.documentPageIndex(page)
	if err != nil {
		return "", err
	}
	return t.doc.PageText(index)
}

// PageLinks is a page's links, for plugins, answered by the tab as
// PageText is.
func (t *tab) PageLinks(page int) ([]config.DocumentPageLink, error) {
	t.documentAPIMu.Lock()
	defer t.documentAPIMu.Unlock()
	index, err := t.documentPageIndex(page)
	if err != nil {
		return nil, err
	}
	links, err := t.linksForPageLocked(index)
	if err != nil {
		return nil, err
	}
	return pageLinks(links), nil
}

func (t *tab) documentPageIndex(page int) (int, error) {
	if t.doc == nil {
		return 0, fmt.Errorf("document unavailable")
	}
	if page < 1 || page > t.pageCount {
		return 0, fmt.Errorf("page %d out of range [1,%d]", page, t.pageCount)
	}
	return page - 1, nil
}

// CurrentDocumentHost is what answers for the document shown: its tab,
// which plugins' jobs keep hold of while other tabs are shown.
func (a *App) CurrentDocumentHost() any { return a.tab }

func documentPage(page int) int {
	if page < 0 {
		return 0
	}
	return page + 1
}

func optionalCoordinate(value float64, present bool) *float64 {
	if !present {
		return nil
	}
	return &value
}

func quadRect(quad mupdf.Quad) config.DocumentRect {
	x0 := math.Min(math.Min(float64(quad.UL.X), float64(quad.UR.X)), math.Min(float64(quad.LL.X), float64(quad.LR.X)))
	y0 := math.Min(math.Min(float64(quad.UL.Y), float64(quad.UR.Y)), math.Min(float64(quad.LL.Y), float64(quad.LR.Y)))
	x1 := math.Max(math.Max(float64(quad.UL.X), float64(quad.UR.X)), math.Max(float64(quad.LL.X), float64(quad.LR.X)))
	y1 := math.Max(math.Max(float64(quad.UL.Y), float64(quad.UR.Y)), math.Max(float64(quad.LL.Y), float64(quad.LR.Y)))
	return config.DocumentRect{X0: x0, Y0: y0, X1: x1, Y1: y1}
}

func documentRect(rect mupdf.Rect) config.DocumentRect {
	return config.DocumentRect{X0: float64(rect.X0), Y0: float64(rect.Y0), X1: float64(rect.X1), Y1: float64(rect.Y1)}
}

// SupportedExtensions and SupportsPath report what the linked MuPDF build can
// open, so pickers and plugins offer the real format set rather than assuming
// PDF only.
func (a *App) SupportedExtensions() []string { return mupdf.SupportedExtensions() }

func (a *App) SupportsPath(path string) bool { return mupdf.SupportsPath(path) }
