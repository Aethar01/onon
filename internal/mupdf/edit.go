package mupdf

/*
#include <stdlib.h>
#include "mupdf_bridge.h"
#include <mupdf/pdf.h>
*/
import "C"

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

// IsPDF reports whether the document is a PDF, which can be edited and saved.
func (d *Document) IsPDF() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ensureOpenLocked() == nil && C.onon_is_pdf(d.handle) != 0
}

// Save writes the document to path. Saving over the open file appends the
// changes incrementally when the PDF allows it, and otherwise replaces it
// with a whole new copy.
func (d *Document) Save(path, openPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureOpenLocked(); err != nil {
		return err
	}
	if sameFile(path, openPath) && C.onon_can_save_incrementally(d.handle) != 0 {
		return d.saveLocked(path, true)
	}
	return d.replaceLocked(path)
}

// replaceLocked writes a whole copy of the document beside path and renames
// it into place, so a save that fails leaves the file there as it was. A
// symlink stays one, the file it leads to being replaced, and a file keeps
// its permissions.
func (d *Document) replaceLocked(path string) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	// In a directory only the user can read, as the copy has the default
	// permissions until it is given the file's.
	dir, err := os.MkdirTemp(filepath.Dir(path), ".onon-save-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, filepath.Base(path))
	if err := d.saveLocked(tmp, false); err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil {
		if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return os.Rename(tmp, path)
}

func cPoint(p Point) C.onon_point { return C.onon_point{x: C.float(p.X), y: C.float(p.Y)} }

func (d *Document) saveLocked(path string, incremental bool) error {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	inc := C.int(0)
	if incremental {
		inc = 1
	}
	var cerr *C.char
	if C.onon_save(d.handle, cpath, inc, &cerr) == 0 {
		return consumeError("save", cerr)
	}
	return nil
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(ai, bi)
	}
	absA, _ := filepath.Abs(a)
	absB, _ := filepath.Abs(b)
	return absA == absB
}

// WidgetKind is the kind of a PDF form field.
type WidgetKind int

const (
	WidgetOther WidgetKind = iota
	WidgetText
	WidgetCheckbox
	WidgetRadio
	WidgetChoice
)

// Widget is a form field on a page; Index identifies it for editing.
type Widget struct {
	Index     int
	Kind      WidgetKind
	ReadOnly  bool
	Multiline bool // a text field of more than one line
	Bounds    Rect
	Value     string
}

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// WidgetAt returns the form field under point p on page, if any.
func (d *Document) WidgetAt(page int, p Point) (Widget, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return Widget{}, false, err
	}
	if C.onon_is_pdf(d.handle) == 0 {
		return Widget{}, false, nil
	}
	var info C.onon_widget_info
	var cerr *C.char
	if C.onon_widget_at(d.handle, C.int(page), C.float(p.X), C.float(p.Y), &info, &cerr) == 0 {
		return Widget{}, false, consumeError("find form field", cerr)
	}
	if info.index < 0 {
		return Widget{}, false, nil
	}
	defer C.free(unsafe.Pointer(info.value))
	w := Widget{
		Index:     int(info.index),
		ReadOnly:  info.readonly != 0,
		Multiline: info.multiline != 0,
		Bounds:    Rect{X0: float32(info.rect.x0), Y0: float32(info.rect.y0), X1: float32(info.rect.x1), Y1: float32(info.rect.y1)},
		Value:     goString(info.value),
	}
	switch info._type {
	case C.PDF_WIDGET_TYPE_TEXT:
		w.Kind = WidgetText
		w.Value = lineBreaks.Replace(w.Value) // PDF writes them as it likes
	case C.PDF_WIDGET_TYPE_CHECKBOX:
		w.Kind = WidgetCheckbox
	case C.PDF_WIDGET_TYPE_RADIOBUTTON:
		w.Kind = WidgetRadio
	case C.PDF_WIDGET_TYPE_COMBOBOX, C.PDF_WIDGET_TYPE_LISTBOX:
		w.Kind = WidgetChoice
	}
	return w, true, nil
}

// WidgetOptions returns the choices of a choice field.
func (d *Document) WidgetOptions(page, index int) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return nil, err
	}
	var raw **C.char
	var count C.int
	var cerr *C.char
	if C.onon_widget_options(d.handle, C.int(page), C.int(index), &raw, &count, &cerr) == 0 {
		return nil, consumeError("form field options", cerr)
	}
	defer C.onon_free_strings(raw, count)
	options := make([]string, int(count))
	for i, s := range unsafe.Slice(raw, int(count)) {
		options[i] = C.GoString(s)
	}
	return options, nil
}

// SetWidgetValue sets a text or choice field's value.
func (d *Document) SetWidgetValue(page, index int, value string) error {
	cvalue := C.CString(value)
	defer C.free(unsafe.Pointer(cvalue))
	return d.editWidget(page, index, cvalue)
}

// ToggleWidget toggles a check box or radio button.
func (d *Document) ToggleWidget(page, index int) error { return d.editWidget(page, index, nil) }

func (d *Document) editWidget(page, index int, value *C.char) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return err
	}
	var cerr *C.char
	if C.onon_widget_edit(d.handle, C.int(page), C.int(index), value, &cerr) == 0 {
		return consumeError("edit form field", cerr)
	}
	d.editedLocked(-1) // a field can be on other pages too, or have others worked out from it
	return nil
}

// edited notes that an edit was made to page, or with a page below zero to
// one or more unknown, for undoing it to reload only that.
func (d *Document) editedLocked(page int) {
	if at := int(C.onon_edit_position(d.handle)); at > 0 {
		for len(d.editPages) < at {
			d.editPages = append(d.editPages, -1)
		}
		d.editPages = append(d.editPages[:at-1], page)
	}
	d.forgetTextLocked(page)
}

func (d *Document) forgetTextLocked(page int) {
	if page < 0 {
		d.texts.clear()
	} else {
		d.texts.forget(page)
	}
}

// Undo reverts the last edit, returning the page it was to, or -1 when it may
// have been to any.
func (d *Document) Undo() (int, error) { return d.undo(false) }

// Redo reapplies the last undone edit, returning its page as Undo does.
func (d *Document) Redo() (int, error) { return d.undo(true) }

func (d *Document) undo(redo bool) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureOpenLocked(); err != nil {
		return -1, err
	}
	edit, r := int(C.onon_edit_position(d.handle))-1, C.int(0)
	if redo {
		edit, r = edit+1, 1
	}
	page := -1
	if edit >= 0 && edit < len(d.editPages) {
		page = d.editPages[edit]
	}
	var cerr *C.char
	if C.onon_undo(d.handle, r, C.int(page), &cerr) == 0 {
		return -1, consumeError("", cerr)
	}
	d.forgetTextLocked(page)
	return page, nil
}
