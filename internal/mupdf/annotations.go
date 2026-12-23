package mupdf

/*
#include <stdlib.h>
#include "mupdf_bridge.h"
#include <mupdf/pdf.h>
*/
import "C"

import (
	"errors"
	"strings"
	"time"
	"unsafe"
)

// AnnotationKind is the kind of an annotation, of those onon adds.
type AnnotationKind int

const (
	AnnotationOther AnnotationKind = iota
	AnnotationHighlight
	AnnotationUnderline
	AnnotationStrikeOut
	AnnotationNote // an icon on the page with a note, marking no text
)

var annotationTypes = map[AnnotationKind]C.enum_pdf_annot_type{
	AnnotationHighlight: C.PDF_ANNOT_HIGHLIGHT,
	AnnotationUnderline: C.PDF_ANNOT_UNDERLINE,
	AnnotationStrikeOut: C.PDF_ANNOT_STRIKE_OUT,
	AnnotationNote:      C.PDF_ANNOT_TEXT,
}

var errNothingToAnnotate = errors.New("nothing to annotate")

// Annotation is an annotation on a page, whichever app made it. ID names it
// for editing, and stays its own as others come and go.
type Annotation struct {
	ID       int
	Kind     AnnotationKind
	Type     string // as named by PDF, e.g. "Highlight"
	Note     string
	Author   string
	Color    [3]uint8
	HasColor bool
	Quads    []Quad // the text it marks, if it marks any
	Bounds   Rect
	Modified time.Time // zero when it does not say
	Hidden   bool      // not to be shown on screen
}

// Contains reports whether p is on the annotation.
func (a *Annotation) Contains(p Point) bool {
	if len(a.Quads) == 0 {
		return a.Bounds.Contains(p)
	}
	for _, q := range a.Quads {
		if q.Bounds().Contains(p) {
			return true
		}
	}
	return false
}

// Bounds is the upright box q is in.
func (q Quad) Bounds() Rect {
	return Rect{
		X0: float32(min(q.UL.X, q.UR.X, q.LL.X, q.LR.X)), Y0: float32(min(q.UL.Y, q.UR.Y, q.LL.Y, q.LR.Y)),
		X1: float32(max(q.UL.X, q.UR.X, q.LL.X, q.LR.X)), Y1: float32(max(q.UL.Y, q.UR.Y, q.LL.Y, q.LR.Y)),
	}
}

// noteLines ends a note's lines with a newline: PDF ends them with a carriage
// return, and apps with either.
var noteLines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// Annotations returns page's annotations in the order they are drawn, later
// ones over earlier. Links, popups and form fields are not included, and a
// document that is not a PDF has none.
func (d *Document) Annotations(page int) ([]Annotation, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return nil, err
	}
	if C.onon_is_pdf(d.handle) == 0 {
		return nil, nil
	}
	var result C.onon_annot_result
	var cerr *C.char
	if C.onon_page_annots(d.handle, C.int(page), &result, &cerr) == 0 {
		return nil, consumeError("read annotations", cerr)
	}
	defer C.onon_free_annots(&result)
	if result.count == 0 {
		return nil, nil
	}
	annots := make([]Annotation, int(result.count))
	for i, raw := range unsafe.Slice(result.annots, int(result.count)) {
		a := Annotation{
			ID: int(raw.id), Type: goString(raw.type_name), Author: goString(raw.author),
			Note:     noteLines.Replace(goString(raw.contents)),
			HasColor: raw.has_color != 0, Hidden: raw.hidden != 0,
			Bounds: Rect{X0: float32(raw.rect.x0), Y0: float32(raw.rect.y0), X1: float32(raw.rect.x1), Y1: float32(raw.rect.y1)},
		}
		for kind, t := range annotationTypes {
			if C.enum_pdf_annot_type(raw._type) == t {
				a.Kind = kind
			}
		}
		for c := range a.Color {
			a.Color[c] = uint8(max(0, min(1, float32(raw.rgb[c])))*255 + 0.5)
		}
		a.Quads = copyQuads(raw.quads, int(raw.quad_count))
		if raw.modified > 0 {
			a.Modified = time.Unix(int64(raw.modified), 0)
		}
		annots[i] = a
	}
	return annots, nil
}

// AddAnnotation adds an annotation of kind to page in color, over quads or,
// for a note's icon, in the first of them, with note as its text unless that
// is empty, and returns its ID.
func (d *Document) AddAnnotation(page int, kind AnnotationKind, quads []Quad, color [3]uint8, note string) (int, error) {
	t, ok := annotationTypes[kind]
	if !ok || len(quads) == 0 {
		return 0, errNothingToAnnotate
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return 0, err
	}
	cquads := make([]C.onon_quad, len(quads))
	for i, q := range quads {
		cquads[i] = C.onon_quad{ul: cPoint(q.UL), ur: cPoint(q.UR), ll: cPoint(q.LL), lr: cPoint(q.LR)}
	}
	cnote := C.CString(note)
	defer C.free(unsafe.Pointer(cnote))
	rgb := cColor(color)
	var id C.int
	var cerr *C.char
	if C.onon_add_annot(d.handle, C.int(page), C.int(t), &cquads[0], C.int(len(cquads)), &rgb[0], cnote, &id, &cerr) == 0 {
		return 0, consumeError("annotate", cerr)
	}
	d.editedLocked(page)
	return int(id), nil
}

func cColor(color [3]uint8) [3]C.float {
	return [3]C.float{C.float(color[0]) / 255, C.float(color[1]) / 255, C.float(color[2]) / 255}
}

// DeleteAnnotation removes the annotation id from page.
func (d *Document) DeleteAnnotation(page, id int) error {
	return d.editAnnotation(page, id, -1, nil, nil)
}

// AnnotationEdit is what to change of an annotation, each left as it was if
// nil or AnnotationOther. Only one that marks text can be of another kind,
// and only of one that does too.
type AnnotationEdit struct {
	Kind  AnnotationKind
	Color *[3]uint8
	Note  *string
}

// EditAnnotation changes the annotation id on page.
func (d *Document) EditAnnotation(page, id int, edit AnnotationEdit) error {
	if edit == (AnnotationEdit{}) {
		return nil
	}
	kind := C.int(-1)
	if t, ok := annotationTypes[edit.Kind]; ok {
		if edit.Kind == AnnotationNote {
			return errNothingToAnnotate
		}
		kind = C.int(t)
	}
	var rgb *C.float
	if edit.Color != nil {
		c := cColor(*edit.Color)
		rgb = &c[0]
	}
	var note *C.char
	if edit.Note != nil {
		note = C.CString(*edit.Note)
		defer C.free(unsafe.Pointer(note))
	}
	return d.editAnnotation(page, id, kind, rgb, note)
}

func (d *Document) editAnnotation(page, id int, kind C.int, rgb *C.float, note *C.char) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return err
	}
	var cerr *C.char
	if C.onon_edit_annot(d.handle, C.int(page), C.int(id), kind, rgb, note, &cerr) == 0 {
		return consumeError("edit annotation", cerr)
	}
	d.editedLocked(page)
	return nil
}
