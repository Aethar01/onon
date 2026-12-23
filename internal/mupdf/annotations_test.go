package mupdf

import (
	"bytes"
	"image"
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
	if err := doc.EditAnnotation(0, ids[2], AnnotationEdit{Color: &red, Note: &text}); err != nil {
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

func TestAnnotationsChangeKind(t *testing.T) {
	path := testpdf.Write(t, "hello")
	doc := mustOpen(t, path)
	id, err := doc.AddAnnotation(0, AnnotationHighlight, []Quad{lineQuad(100)}, [3]uint8{255, 255, 0}, "kept")
	if err != nil {
		t.Fatal(err)
	}
	icon, err := doc.AddAnnotation(0, AnnotationNote, []Quad{lineQuad(200)}, [3]uint8{255, 255, 0}, "icon")
	if err != nil {
		t.Fatal(err)
	}
	// lit is whether the middle of what it marks is coloured, as a highlight's is.
	lit := func() bool {
		t.Helper()
		renderer, err := doc.NewRenderer()
		if err != nil {
			t.Fatal(err)
		}
		defer renderer.Close()
		page, err := renderer.Render(0, 1, image.Rect(120, 104, 122, 106), 8)
		if err != nil {
			t.Fatal(err)
		}
		defer page.Close()
		r, g, b, _ := page.Image.At(page.Image.Bounds().Min.X, page.Image.Bounds().Min.Y).RGBA()
		return r != g || g != b
	}
	if !lit() {
		t.Fatal("the highlight is not drawn")
	}
	red := [3]uint8{255, 0, 0}
	if err := doc.EditAnnotation(0, id, AnnotationEdit{Kind: AnnotationUnderline, Color: &red}); err != nil {
		t.Fatal(err)
	}
	if lit() {
		t.Fatal("an underline is drawn as the highlight it was")
	}
	if err := doc.EditAnnotation(0, icon, AnnotationEdit{Kind: AnnotationUnderline}); err == nil {
		t.Fatal("made an icon into an underline")
	}
	if err := doc.Save(path, path); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*Document{doc, mustOpen(t, path)} {
		annots := annotationsOf(t, d, 0)
		if a := annots[0]; len(annots) != 2 || a.ID != id || a.Kind != AnnotationUnderline || a.Note != "kept" || a.Color != red || len(a.Quads) != 1 {
			t.Fatalf("changed to %+v", annots)
		}
	}
	if _, err := doc.Undo(); err != nil {
		t.Fatal(err)
	}
	if a := annotationsOf(t, doc, 0)[0]; a.Kind != AnnotationHighlight || a.Note != "kept" || !lit() {
		t.Fatalf("undone to %+v", a)
	}
}

func TestNotesIconsCanBeLeftOut(t *testing.T) {
	path := testpdf.Write(t, "hello")
	doc := mustOpen(t, path)
	for i, kind := range []AnnotationKind{AnnotationNote, AnnotationHighlight} {
		if _, err := doc.AddAnnotation(0, kind, []Quad{lineQuad(float64(200 + 100*i))}, [3]uint8{255, 0, 0}, "note"); err != nil {
			t.Fatal(err)
		}
	}
	if err := doc.Save(path, path); err != nil {
		t.Fatal(err)
	}
	drawn := func(opts OpenOptions) (pages [3][]byte, content Rect) {
		t.Helper()
		doc, err := Open(path, opts)
		if err != nil {
			t.Fatal(err)
		}
		defer doc.Close()
		renderer, err := doc.NewRenderer()
		if err != nil {
			t.Fatal(err)
		}
		defer renderer.Close()
		for i, y := range []int{80, 190, 290} { // the text, the icon and the highlight
			part, err := renderer.Render(0, 1, image.Rect(60, y, 300, y+40), 8)
			if err != nil {
				t.Fatal(err)
			}
			b := part.Image.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					r, g, bl, _ := part.Image.At(x, y).RGBA()
					pages[i] = append(pages[i], byte(r>>8), byte(g>>8), byte(bl>>8))
				}
			}
			part.Close()
		}
		if content, err = doc.ContentBounds(0); err != nil {
			t.Fatal(err)
		}
		return pages, content
	}
	with, all := drawn(OpenOptions{})
	without, kept := drawn(OpenOptions{HideNotes: true})
	if !bytes.Equal(with[0], without[0]) || !bytes.Equal(with[2], without[2]) {
		t.Fatal("leaving out notes changed the rest of the page")
	}
	blank := bytes.Repeat([]byte{255}, len(without[1]))
	if bytes.Equal(with[1], blank) || !bytes.Equal(without[1], blank) {
		t.Fatal("the icon is not left out only when asked")
	}
	if all != kept {
		t.Fatalf("the page's content is %+v without notes, %+v with", kept, all)
	}
}
