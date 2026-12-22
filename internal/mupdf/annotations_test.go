package mupdf

import (
	"path/filepath"
	"testing"

	"onon/internal/testpdf"
)

func lineQuad(y float64) Quad {
	return Quad{UL: Point{X: 72, Y: y}, UR: Point{X: 150, Y: y}, LL: Point{X: 72, Y: y + 14}, LR: Point{X: 150, Y: y + 14}}
}

func annotationsOf(t *testing.T, doc *Document, page int) []Annotation {
	t.Helper()
	annots, err := doc.Annotations(page)
	if err != nil {
		t.Fatal(err)
	}
	return annots
}

func TestAnnotationsKeepTheirNotesAndIDsThroughEditsAndSaving(t *testing.T) {
	path := testpdf.Write(t, "hello")
	doc := mustOpen(t, path)
	const note = "First line\nsecond, café → 日本 (with) \\brackets"
	var ids []int
	for i, kind := range []AnnotationKind{AnnotationHighlight, AnnotationUnderline, AnnotationStrikeOut, AnnotationNote} {
		id, err := doc.AddAnnotation(0, kind, []Quad{lineQuad(float64(100 + 40*i))}, [3]uint8{255, 128, 0}, note)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	check := func(doc *Document) {
		t.Helper()
		annots := annotationsOf(t, doc, 0)
		if len(annots) != 4 {
			t.Fatalf("read %d annotations, want 4", len(annots))
		}
		for i, a := range annots {
			if a.ID != ids[i] || a.Kind != AnnotationHighlight+AnnotationKind(i) || a.Note != note || a.Color != [3]uint8{255, 128, 0} || !a.HasColor || a.Modified.IsZero() {
				t.Fatalf("annotation %d = %+v", i, a)
			}
			if at := (Point{X: 80, Y: float64(105 + 40*i)}); !a.Contains(at) || a.Contains(Point{X: 80, Y: 400}) {
				t.Fatalf("annotation %d is not at %v: %+v", i, at, a)
			}
		}
	}
	check(doc)

	// Deleting the first leaves the others' IDs, and undoing brings back its own.
	if err := doc.DeleteAnnotation(0, ids[0]); err != nil {
		t.Fatal(err)
	}
	red, text := [3]uint8{255, 0, 0}, "changed"
	if err := doc.EditAnnotation(0, ids[2], &red, &text); err != nil {
		t.Fatal(err)
	}
	annots := annotationsOf(t, doc, 0)
	if len(annots) != 3 || annots[1].ID != ids[2] || annots[1].Note != text || annots[1].Color != red || annots[0].Note != note {
		t.Fatalf("after editing: %+v", annots)
	}
	if err := doc.DeleteAnnotation(0, ids[0]); err == nil {
		t.Fatal("deleted an annotation already gone")
	}
	for range 2 {
		if page, err := doc.Undo(); err != nil || page != 0 {
			t.Fatalf("undo = page %d, %v", page, err)
		}
	}
	check(doc)

	for _, to := range []string{path, filepath.Join(t.TempDir(), "copy.pdf")} { // in place, and a whole copy
		if err := doc.Save(to, path); err != nil {
			t.Fatal(err)
		}
		check(mustOpen(t, to))
	}
}

func TestUndoGivesTheEditsPage(t *testing.T) {
	doc := mustOpen(t, testpdf.WritePages(t, []string{"one"}, []string{"two"}, []string{"three"}))
	add := func(page int) {
		t.Helper()
		if _, err := doc.AddAnnotation(page, AnnotationHighlight, []Quad{lineQuad(80)}, [3]uint8{255, 0, 0}, ""); err != nil {
			t.Fatal(err)
		}
	}
	step := func(name string, run func() (int, error), page int) {
		t.Helper()
		if got, err := run(); err != nil || got != page {
			t.Fatalf("%s = page %d, %v; want page %d", name, got, err, page)
		}
	}
	add(2)
	add(0)
	add(1)
	step("undo", doc.Undo, 1)
	step("undo", doc.Undo, 0)
	step("redo", doc.Redo, 0)
	add(2) // in place of the edit to page 1
	step("undo", doc.Undo, 2)
	step("undo", doc.Undo, 0)
	step("undo", doc.Undo, 2)
	for page := range 3 {
		if annots := annotationsOf(t, doc, page); len(annots) != 0 {
			t.Fatalf("page %d has %+v after undoing everything", page, annots)
		}
	}
	if _, err := doc.Undo(); err == nil {
		t.Fatal("undid more than was done")
	}
}

func TestFormFieldsAreNotAnnotations(t *testing.T) {
	if annots := annotationsOf(t, mustOpen(t, testpdf.WriteForm(t)), 0); len(annots) != 0 {
		t.Fatalf("a form has %+v", annots)
	}
}
