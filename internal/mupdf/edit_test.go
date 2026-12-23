package mupdf

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"onon/internal/testpdf"
)

func TestSavingAWholeCopyKeepsTheSymlinkAndPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks and file modes")
	}
	data, err := os.ReadFile(testpdf.Write(t, "hello"))
	if err != nil {
		t.Fatal(err)
	}
	dir, links := t.TempDir(), t.TempDir()
	real, link := filepath.Join(dir, "real.pdf"), filepath.Join(links, "link.pdf")
	// Without its end the file is repaired as it opens, which rules out an
	// incremental save.
	if err := os.WriteFile(real, data[:len(data)-30], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(link, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	quad := Quad{UL: Point{X: 10, Y: 10}, UR: Point{X: 50, Y: 10}, LL: Point{X: 10, Y: 20}, LR: Point{X: 50, Y: 20}}
	if _, err := doc.AddAnnotation(0, AnnotationHighlight, []Quad{quad}, [3]uint8{255, 255, 0}, ""); err != nil {
		t.Fatal(err)
	}
	if err := doc.Save(link, link); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link is no longer one: %v %v", info, err)
	}
	info, err := os.Stat(real)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved file: %v %v, want permissions 0600", info, err)
	}
	saved, err := Open(real, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	if annots, err := saved.Annotations(0); err != nil || len(annots) != 1 {
		t.Fatalf("the highlight was not saved to the file linked to: %+v err=%v", annots, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".onon-save-*")); len(left) > 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

func TestSavingAgainKeepsWhatWasSavedBefore(t *testing.T) {
	path := testpdf.Write(t, "hello")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc := mustOpen(t, path)
	other := filepath.Join(t.TempDir(), "copy.pdf")
	add := func() {
		t.Helper()
		if _, err := doc.AddAnnotation(0, AnnotationHighlight, []Quad{lineQuad(100)}, [3]uint8{255, 255, 0}, ""); err != nil {
			t.Fatal(err)
		}
	}
	history := func(move func() (int, error)) func() {
		return func() {
			t.Helper()
			if _, err := move(); err != nil {
				t.Fatal(err)
			}
		}
	}
	undo, redo := history(doc.Undo), history(doc.Redo)
	for i, step := range []struct {
		do   func()
		want int
	}{
		{add, 1}, {add, 2}, {undo, 1}, {redo, 2}, {add, 3}, {undo, 2}, {undo, 1}, {undo, 0}, {redo, 1}, {add, 2},
	} {
		step.do()
		// A copy saved first must not leave the document's own save with nothing.
		for _, to := range []string{other, path} {
			if err := doc.Save(to, path); err != nil {
				t.Fatal(err)
			}
			saved, err := Open(to, OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			n := len(annotationsOf(t, saved, 0))
			saved.Close()
			if n != step.want {
				t.Fatalf("step %d saved %d annotations to %s, want %d", i, n, filepath.Base(to), step.want)
			}
		}
		// The file is the original and one lot of changes, which follows on
		// from it, or with nothing left to change the original itself.
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if step.want == 0 {
			if !bytes.Equal(data, original) {
				t.Fatalf("step %d, undoing everything, left the file changed", i)
			}
			continue
		}
		_, prev, _ := bytes.Cut(original, []byte("startxref\n"))
		prev, _, _ = bytes.Cut(prev, []byte("\n"))
		if !bytes.HasPrefix(data, original) || bytes.Count(data, []byte("startxref")) != 2 || !bytes.Contains(data[len(original):], append([]byte("/Prev "), prev...)) {
			t.Fatalf("step %d did not add its changes to the original:\n%s", i, data[len(original):])
		}
		if n := len(annotationsOf(t, doc, 0)); n != step.want {
			t.Fatalf("step %d left %d annotations, want %d", i, n, step.want)
		}
	}
}

func TestFieldOnTwoPagesChangesOnBoth(t *testing.T) {
	doc, err := Open(testpdf.WriteObjects(t, []string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[5 0 R]/DA(/Helv 12 Tf 0 g)/DR<</Font<</Helv 8 0 R>>>>>>>>",
		"<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Annots[6 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Annots[7 0 R]>>",
		"<</FT/Tx/T(name)/V(Ada)/DA(/Helv 12 Tf 0 g)/Kids[6 0 R 7 0 R]>>",
		"<</Type/Annot/Subtype/Widget/Parent 5 0 R/Rect[100 700 300 720]/P 3 0 R/F 4>>",
		"<</Type/Annot/Subtype/Widget/Parent 5 0 R/Rect[100 700 300 720]/P 4 0 R/F 4>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	}), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	render := func(page int) []byte {
		t.Helper()
		rendered, err := renderer.Render(page, 1, image.Rect(100, 70, 300, 95), 8)
		if err != nil {
			t.Fatal(err)
		}
		defer rendered.Close()
		return bytes.Clone(rendered.Image.Pix)
	}
	was := render(1)
	render(0)
	if err := doc.SetWidgetValue(0, 0, "Grace Hopper"); err != nil {
		t.Fatal(err)
	}
	if now := render(1); bytes.Equal(now, was) || !bytes.Equal(now, render(0)) {
		t.Fatal("the field still shows its old value on the other page")
	}
	if _, err := doc.Undo(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(render(1), was) {
		t.Fatal("undo left the new value on the other page")
	}
}
