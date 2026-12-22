package mupdf

import (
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
	if err := doc.AddHighlight(0, []Quad{quad}, [3]uint8{255, 255, 0}); err != nil {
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
	if _, found, err := saved.AnnotationAt(0, Point{X: 30, Y: 15}); err != nil || !found {
		t.Fatalf("the highlight was not saved to the file linked to: found=%t err=%v", found, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".onon-save-*")); len(left) > 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}
