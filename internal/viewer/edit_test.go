package viewer

import (
	"os"
	"path/filepath"
	"testing"

	"onon/internal/config"
	"onon/internal/mupdf"
	"onon/internal/testpdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func TestQuitWithUnsavedEditsNeedsConfirmation(t *testing.T) {
	app := testLayoutApp(1)
	app.markEdited()
	app.runCommand(":q")
	if app.quit {
		t.Fatal("quit with unsaved edits did not warn first")
	}
	app.runCommand(":q")
	if !app.quit {
		t.Fatal("second :q did not quit")
	}

	app = testLayoutApp(1)
	app.markEdited()
	app.runCommand(":q!")
	if !app.quit {
		t.Fatal(":q! did not quit")
	}
}

func TestWriteSavesCopyAndInPlace(t *testing.T) {
	path := testpdf.Write(t, "hello")
	doc, err := mupdf.Open(path, mupdf.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	app := testLayoutApp(1)
	app.doc, app.docPath, app.docFile = doc, path, path

	copyPath := filepath.Join(filepath.Dir(path), "copy.pdf")
	app.markEdited()
	app.runCommand(":w " + copyPath)
	if _, err := os.Stat(copyPath); err != nil || !app.unsaved {
		t.Fatalf("copy: stat err=%v unsaved=%v (a copy leaves the edits unsaved here)", err, app.unsaved)
	}
	app.runCommand(":w")
	if app.unsaved {
		t.Fatalf("in-place write left unsaved set: %s", app.message)
	}
	if reopened, err := mupdf.Open(path, mupdf.OpenOptions{}); err != nil {
		t.Fatalf("saved file does not open: %v", err)
	} else {
		reopened.Close()
	}
}

func TestUndoTracksSavedState(t *testing.T) {
	app, screenX, lineY := testSelectionApp(t, "select this text")
	app.docPath = t.TempDir() + "/doc.pdf"
	highlight := func() {
		app.handleSDLMouseButton(&sdl.MouseButtonEvent{Type: sdl.EventMouseButtonDown, Button: uint8(sdl.ButtonLeft), Clicks: 2, X: screenX(120), Y: lineY})
		app.config.AnnotationColors = config.Default().AnnotationColors
		app.highlightSelection(0)
	}

	highlight()
	app.savedPos = app.editPos // as if written
	app.unsaved = false
	highlight()
	if !app.unsaved {
		t.Fatal("second highlight not unsaved")
	}
	app.runAction("undo")
	if app.unsaved {
		t.Fatalf("undo back to the saved state still unsaved (%s)", app.message)
	}
	app.runAction("undo")
	if !app.unsaved {
		t.Fatal("undo past the saved state not unsaved")
	}
	highlight() // a new edit here drops the redo history containing the saved state
	app.runAction("undo")
	app.runAction("redo")
	if !app.unsaved {
		t.Fatal("saved state reachable after the redo history was replaced")
	}
	app.runAction("redo")
	if app.message != "nothing to redo" {
		t.Fatalf("redo past the end: %q", app.message)
	}
}

func TestAutosave(t *testing.T) {
	path := testpdf.Write(t, "one two three")
	app := tabsApp(t, path)
	app.setKeyBindings(app.config.KeyBindings)
	app.config.AnnotationColors = config.Default().AnnotationColors
	saved := func() int { return annotationsIn(t, path) }
	highlight := func() {
		tokens(app, "v", "v", "e")
		app.runCommand(":highlight")
		app.endCaret()
		app.autosave() // as the event loop does after events
	}
	highlight()
	if saved() != 0 || !app.unsaved {
		t.Fatal("saved without being asked to")
	}
	app.config.Autosave = true
	highlight()
	if saved() != 2 || app.unsaved || app.message != "highlighted" {
		t.Fatalf("autosave left %d saved, unsaved %v, saying %q", saved(), app.unsaved, app.message)
	}
	app.runAction("undo")
	app.autosave()
	if saved() != 1 || app.unsaved {
		t.Fatalf("undoing left %d saved, unsaved %v", saved(), app.unsaved)
	}
	// An edit made as the window closes is saved rather than warned about.
	tokens(app, "v", "v", "e")
	app.runCommand(":highlight")
	if !app.confirmDiscard("quitting") || saved() != 2 {
		t.Fatalf("quitting: %d saved, saying %q", saved(), app.message)
	}
}

func TestAutosaveOnLeavingTabs(t *testing.T) {
	first, second := testpdf.Write(t, "one two"), testpdf.Write(t, "three four")
	app := tabsApp(t, first)
	if err := app.OpenTab(second); err != nil {
		t.Fatal(err)
	}
	app.setKeyBindings(app.config.KeyBindings)
	app.config.AnnotationColors = config.Default().AnnotationColors
	app.config.Autosave = true
	mark := func() string {
		tokens(app, "v", "v", "e")
		app.runCommand(":highlight")
		return app.docPath
	}
	left := mark()
	app.runAction("next_tab")
	if app.docPath == left {
		t.Fatal("still on the same tab")
	}
	if n := annotationsIn(t, left); n != 1 {
		t.Fatalf("leaving the tab saved %d", n)
	}
	shown := mark()
	if !app.confirmQuit("quitting") || annotationsIn(t, shown) != 1 {
		t.Fatalf("quitting saved %d, saying %q", annotationsIn(t, shown), app.message)
	}
}

// annotationsIn counts the annotations on the first page of the file at path.
func annotationsIn(t *testing.T, path string) int {
	t.Helper()
	doc, err := mupdf.Open(path, mupdf.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	annots, err := doc.Annotations(0)
	if err != nil {
		t.Fatal(err)
	}
	return len(annots)
}
