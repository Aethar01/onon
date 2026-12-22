package mupdf

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"onon/internal/testpdf"
)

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
		quad := Quad{UL: Point{X: 72, Y: 100}, UR: Point{X: 150, Y: 100}, LL: Point{X: 72, Y: 114}, LR: Point{X: 150, Y: 114}}
		if err := doc.AddHighlight(0, []Quad{quad}, [3]uint8{255, 255, 0}); err != nil {
			t.Fatal(err)
		}
	}
	history := func(move func() error) func() {
		return func() {
			t.Helper()
			if err := move(); err != nil {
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
			data, err := os.ReadFile(to)
			if err != nil {
				t.Fatal(err)
			}
			n := bytes.Count(data, []byte("/Subtype/Highlight"))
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
	}
}
