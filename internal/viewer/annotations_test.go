package viewer

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"onon/internal/config"
	"onon/internal/mupdf"
	"onon/internal/testpdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func annotationApp(t *testing.T, pages ...[]string) *App {
	t.Helper()
	app := caretApp(t, pages...)
	app.config.Annotations = config.Default().Annotations
	return app
}

// openNoteHere opens the note of what is selected or annotated here, by the
// annotate key and the list it opens.
func openNoteHere(app *App) {
	tokens(app, "i")
	if view := app.activeUIView(); view != nil && view.id == annotateMenuID {
		noteKey(app, sdl.Keycode7, 0)
	}
}

// typeNote types into the note open and closes it.
func typeNote(t *testing.T, app *App, text string) {
	t.Helper()
	if app.note == nil {
		t.Fatalf("no note open: %q", app.message)
	}
	app.ignoreText = ""
	if !app.typeUIText(text) {
		t.Fatal("the note does not take text")
	}
	noteKey(app, sdl.KeycodeEscape, 0)
	if app.note != nil || app.activeUIView() != nil && app.activeUIView().id == noteViewID {
		t.Fatalf("Escape left the note open: %q", app.message)
	}
}

func noteKey(app *App, code sdl.Keycode, mod sdl.Keymod) {
	app.viewKey(app.activeUIView(), &sdl.KeyboardEvent{Type: sdl.EventKeyDown, Key: code, Mod: mod})
}

func notes(t *testing.T, app *App, page int) []string {
	t.Helper()
	annots, err := app.doc.Annotations(page)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, annot := range annots {
		got = append(got, annot.Type+":"+annot.Note)
	}
	return got
}

func wantNotes(t *testing.T, app *App, page int, want ...string) {
	t.Helper()
	if got := notes(t, app, page); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("page %d has %q, want %q (%s)", page+1, got, want, app.message)
	}
}

func TestAnnotateFromTheKeyboard(t *testing.T) {
	app := annotationApp(t, []string{"one two three", "four five"})
	tokens(app, "v", "w", "v", "e")
	openNoteHere(app)
	typeNote(t, app, "about two")
	wantNotes(t, app, 0, "Highlight:about two")
	if app.caret == nil || app.caret.mode != caretMoving || !app.selection.empty() || !app.unsaved {
		t.Fatalf("after the note: caret %+v, selection %q, unsaved %v", app.caret, app.selection.text, app.unsaved)
	}

	// The same key on it edits the note, here from its end.
	openNoteHere(app)
	typeNote(t, app, "!")
	wantNotes(t, app, 0, "Highlight:about two!")

	// One closed as it was changes nothing.
	edits := app.editPos
	openNoteHere(app)
	noteKey(app, sdl.KeycodeEscape, 0)
	if app.editPos != edits {
		t.Fatal("closing a note unchanged made an edit")
	}

	// Elsewhere there is nothing for it to annotate, but add_note puts one in
	// the margin, found again from its line.
	tokens(app, "j", "$", "i")
	if app.message != "select text to annotate" || app.note != nil || app.activeUIView() != nil {
		t.Fatalf("i on nothing: %q", app.message)
	}
	tokens(app, "g", "n")
	typeNote(t, app, "margin")
	wantNotes(t, app, 0, "Highlight:about two!", "Text:margin")
	openNoteHere(app)
	typeNote(t, app, "al")
	wantNotes(t, app, 0, "Highlight:about two!", "Text:marginal")

	tokens(app, "x")
	wantNotes(t, app, 0, "Highlight:about two!")
	tokens(app, "x") // nothing on this line now
	if !strings.Contains(app.message, "under the cursor") {
		t.Fatalf("x on nothing: %q", app.message)
	}
	tokens(app, "u", "u", "u", "u", "u")
	wantNotes(t, app, 0)
	if app.unsaved {
		t.Fatal("undoing it all left the document unsaved")
	}

	// A selection's note left empty marks nothing.
	tokens(app, "g", "g", "v", "e")
	openNoteHere(app)
	noteKey(app, sdl.KeycodeEscape, 0)
	wantNotes(t, app, 0)
}

func TestTheKeyThatOpensANoteIsNotTyped(t *testing.T) {
	app := annotationApp(t, []string{"one two"})
	tokens(app, "v", "v", "e")
	app.handleSDLKeyDown(&sdl.KeyboardEvent{Type: sdl.EventKeyDown, Key: sdl.KeycodeI})
	app.handleSDLKeyDown(&sdl.KeyboardEvent{Type: sdl.EventKeyDown, Key: sdl.Keycode7})
	if app.note == nil || app.ignoreText != "7" {
		t.Fatalf("note %v, ignoring %q", app.note, app.ignoreText)
	}
	noteKey(app, sdl.KeycodeEscape, 0)
	app.endCaret()
	app.clearSelection()
	x, y, _ := app.pageScreenOrigin(0)
	app.pointer = sdl.FPoint{X: float32(x) + 50, Y: float32(y) + 50}
	app.ignoreText = ""
	app.handleSDLKeyDown(&sdl.KeyboardEvent{Type: sdl.EventKeyDown, Key: sdl.KeycodeG})
	app.handleSDLKeyDown(&sdl.KeyboardEvent{Type: sdl.EventKeyDown, Key: sdl.KeycodeN})
	if app.note == nil || app.ignoreText != "n" {
		t.Fatalf("note %v, ignoring %q", app.note, app.ignoreText)
	}
}

func TestANoteGoesWhereThereIsNoText(t *testing.T) {
	app := annotationApp(t, []string{"one two three", "four five"})
	noteAt := func() mupdf.Rect {
		t.Helper()
		tokens(app, "g", "n")
		typeNote(t, app, "here")
		annots := app.annotationsOn(0)
		return annots[len(annots)-1].Bounds
	}
	middle := func(r mupdf.Rect) (float64, float64) { return float64(r.X0+r.X1) / 2, float64(r.Y0+r.Y1) / 2 }

	// With the pointer it is centred there, even over text.
	x, y, _ := app.pageScreenOrigin(0)
	app.pointer = sdl.FPoint{X: float32(x) + 300, Y: float32(y) + 200}
	_, want, _ := app.pagePointAtScreen(float64(app.pointer.X), float64(app.pointer.Y))
	if gotX, gotY := middle(noteAt()); math.Abs(gotX-want.X) > 0.01 || math.Abs(gotY-want.Y) > 0.01 {
		t.Fatalf("a note at %v,%v, want the pointer's %v", gotX, gotY, want)
	}

	// With the cursor it is left of the line, or right of it where the left
	// has text.
	tokens(app, "v")
	app.placeCaret(caretPos{0, 0})
	line := app.lineAt(app.caret.at).box
	if at := noteAt(); at.X1 > line.X0 || app.textIn(0, at) {
		t.Fatalf("a note at %+v, want it left of %+v", at, line)
	}
	app.runAction("undo")
	page := app.caretPage(0)
	page.lines = append(page.lines, caretLine{box: mupdf.Rect{X0: 0, Y0: line.Y0, X1: line.X0 - 5, Y1: line.Y1}})
	if at := noteAt(); at.X0 < line.X1 {
		t.Fatalf("a note at %+v, want it right of %+v", at, line)
	}
}

func TestNoteMarks(t *testing.T) {
	app := annotationApp(t, []string{"one two"})
	tokens(app, "v", "v", "e")
	app.runCommand(":annotate underline")
	if mark, ok := app.noteMark(&app.annotationsOn(0)[0]); ok {
		t.Fatalf("one without a note is marked at %+v", mark)
	}
	openNoteHere(app)
	typeNote(t, app, "about it")
	annot := app.annotationsOn(0)[0]
	mark, ok := app.noteMark(&annot)
	end := annot.Quads[0].Bounds()
	if !ok || mark.X0 >= end.X1 || mark.X1 <= end.X1 {
		t.Fatalf("mark at %+v, want it at the end of %+v", mark, end)
	}
	// The part of the mark off the text is the annotation's too.
	if at := (mupdf.Point{X: float64(mark.X1) - 0.5, Y: float64(mark.Y0) + 0.5}); annot.Contains(at) || !app.annotationAt(&annot, at) {
		t.Fatalf("the mark at %v is not of the annotation", at)
	}
	annot.Hidden = true
	if _, ok := app.noteMark(&annot); ok {
		t.Fatal("one not to be shown is marked")
	}
}

func TestGoingToANoteShowsIt(t *testing.T) {
	app := annotationApp(t, []string{"one two three", "four five"}, []string{"six"})
	tokens(app, "v")
	for _, at := range []caretPos{{0, 14}, {1, 0}} {
		app.placeCaret(at)
		tokens(app, "v", "e")
		openNoteHere(app)
		typeNote(t, app, fmt.Sprintf("on page %d", at.page+1))
	}
	shown := func(want string) {
		t.Helper()
		app.revealNotePreview() // as each frame does
		got := ""
		if p := app.notePreview; p != nil && p.view != nil && p.view.visible {
			got = p.target.Note
		}
		if got != want {
			t.Fatalf("shows %q, want %q (%s)", got, want, app.message)
		}
	}
	for _, withCursor := range []bool{true, false} {
		if app.placeCaret(caretPos{0, 0}); withCursor {
			tokens(app, "]")
		} else { // from the middle of the page, below the note
			app.endCaret()
			app.page, app.scrollY = 0, 0
			app.annots.hasVisited = false
			tokens(app, "[")
		}
		shown("on page 1")
		app.hoverNote(1, 1, false) // the pointer moving elsewhere leaves it
		shown("on page 1")
		tokens(app, "]")
		shown("on page 2")
		tokens(app, "<Esc>")
		shown("")
		if withCursor && app.caret == nil {
			t.Fatal("closing the note took the cursor away as well")
		}
		tokens(app, "[")
		shown("on page 1")
		if withCursor {
			tokens(app, "l")
		} else {
			tokens(app, "J")
		}
		shown("")
	}
	app.config.NotePreview = false
	tokens(app, "[")
	shown("")
}

func TestANoteTakesSeveralLines(t *testing.T) {
	app := annotationApp(t, []string{"one two"})
	tokens(app, "v", "v", "e")
	openNoteHere(app)
	app.typeUIText("first")
	noteKey(app, sdl.KeycodeReturn, 0)
	app.typeUIText("second")
	noteKey(app, sdl.KeycodeReturn, sdl.KeymodLCtrl)
	if app.note != nil {
		t.Fatal("Ctrl-Enter left the note open")
	}
	wantNotes(t, app, 0, "Highlight:first\nsecond")
}

func TestANoteIsNotLostAsItsViewCloses(t *testing.T) {
	app := annotationApp(t, []string{"one two"})
	tokens(app, "v", "v", "e")
	openNoteHere(app)
	app.typeUIText("kept")
	if app.confirmDiscard("quitting") {
		t.Fatal("quit with a note being typed, without a warning")
	}
	wantNotes(t, app, 0, "Highlight:kept")
	openNoteHere(app)
	app.typeUIText(" too")
	app.closeAllUI()
	wantNotes(t, app, 0, "Highlight:kept too")
	if app.note != nil {
		t.Fatal("the note is still held as open")
	}
}

func TestMarkingGoesBackToTheCursor(t *testing.T) {
	app := annotationApp(t, []string{"one two three"})
	for args, want := range map[string]string{"underline": "Underline:", "strike out": "StrikeOut:", "strikeout": "StrikeOut:", "green": "Highlight:"} {
		tokens(app, "v", "v", "e")
		app.runCommand(":annotate " + args)
		wantNotes(t, app, 0, want)
		if app.caret == nil || app.caret.mode != caretMoving || !app.selection.empty() {
			t.Fatalf("%s left caret %+v, selection %q", args, app.caret, app.selection.text)
		}
		app.runAction("undo")
		app.endCaret()
	}
}

func colorsOf(app *App, page int) string {
	var got []string
	for _, annot := range app.annotationsOn(page) {
		got = append(got, fmt.Sprintf("%s #%02x%02x%02x", annot.Type, annot.Color[0], annot.Color[1], annot.Color[2]))
	}
	return strings.Join(got, ", ")
}

func TestAnnotateListsWhatItOffers(t *testing.T) {
	app := annotationApp(t, []string{"one two three"})
	is := func(want string) {
		t.Helper()
		if got := colorsOf(app, 0); got != want {
			t.Fatalf("annotated %q, want %q (%s)", got, want, app.message)
		}
	}
	tokens(app, "v", "v", "e", "i")
	view := app.activeUIView()
	if view == nil || view.id != annotateMenuID || len(view.rows) != 7 || view.selected != 0 || view.rows[1].text != "Green highlight" || view.rows[6].text != "Note" {
		t.Fatalf("list = %+v", view)
	}
	noteKey(app, sdl.Keycode2, 0)
	is("Highlight #8ce99a")

	// The one picked last is where it opens next, and H is in its colour.
	app.runAction("undo")
	tokens(app, "v", "e", "i")
	if view = app.activeUIView(); view.selected != 1 {
		t.Fatalf("opened on row %d, want the last picked", view.selected)
	}
	app.closeAllUI()
	tokens(app, "H")
	is("Highlight #8ce99a")

	// On an annotation it changes that, and opens on its note.
	tokens(app, "i")
	if view = app.activeUIView(); view == nil || view.selected != 6 || view.title != "Highlight" {
		t.Fatalf("list on an annotation = %+v", view)
	}
	noteKey(app, sdl.Keycode5, 0)
	is("Underline #1971c2")
	app.runCommand(":annotate note")
	typeNote(t, app, "about it")
	is("Underline #1971c2") // a note leaves the rest as it was
	app.runCommand(":annotate strikeout #010203")
	is("StrikeOut #010203")
	wantNotes(t, app, 0, "StrikeOut:about it")
	app.runCommand(":annotate nonsense")
	if app.message != `no annotation or colour is named "nonsense"` {
		t.Fatalf("an unknown name: %q", app.message)
	}
	is("StrikeOut #010203")
}

func TestAnnotateTakesTheConfiguredNames(t *testing.T) {
	app := annotationApp(t, []string{"one two three"})
	app.config.Annotations = []config.Annotation{
		{Name: "Doubt", Style: "underline", Color: "red", Note: true}, {Name: "Key term", Style: "highlight", Color: "#112233"},
	}
	tokens(app, "v", "v", "e")
	app.runCommand(":annotate doubt")
	typeNote(t, app, "why?")
	wantNotes(t, app, 0, "Underline:why?")
	app.runCommand(":annotate key term")
	if got := colorsOf(app, 0); got != "Highlight #112233" {
		t.Fatalf("annotated %q", got)
	}
	for typed, want := range map[string]string{
		"":           "doubt|key term|highlight|underline|strikeout|note",
		"Key":        "key term",
		"underline ": "underline yellow|underline green|underline blue|underline red|underline orange|underline purple",
		"note r":     "note red",
	} {
		if got := strings.Join(app.annotateCompletions(typed), "|"); got != want {
			t.Errorf("completing %q gives %q, want %q", typed, got, want)
		}
	}
	app.input.Set("annotate key t")
	if items, start, end := app.commandCompletions(); len(items) != 1 || start != 9 || end != 14 {
		t.Fatalf("completing a name with a space: %+v from %d to %d", items, start, end)
	}
}

func TestNextAndPreviousAnnotation(t *testing.T) {
	lines := []string{"one two three", "four five six", "seven eight nine"}
	for _, withCursor := range []bool{false, true} {
		t.Run(fmt.Sprintf("cursor %v", withCursor), func(t *testing.T) {
			app := annotationApp(t, lines, lines, lines)
			tokens(app, "v")
			for i, at := range []caretPos{{0, 0}, {0, 14}, {2, 28}} {
				app.placeCaret(at)
				tokens(app, "v", "e")
				openNoteHere(app)
				typeNote(t, app, fmt.Sprintf("note %d", i))
			}
			app.alignPageToAnchor(0)
			app.placeCaret(caretPos{0, 0})
			if !withCursor {
				app.endCaret()
				app.scrollY = 0
			}
			visit := func(key, want string) {
				t.Helper()
				if tokens(app, key); !strings.Contains(app.message, want) {
					t.Fatalf("%s says %q, want %q", key, app.message, want)
				}
			}
			if withCursor {
				visit("]", "2/3  note 1")
				if app.caret.at != (caretPos{0, 14}) {
					t.Fatalf("the cursor is at %+v", app.caret.at)
				}
			} else {
				for tokens(app, "["); strings.Contains(app.message, "/3"); tokens(app, "[") {
				}
				visit("]", "note")
				for !strings.Contains(app.message, "note 1") {
					tokens(app, "]")
				}
			}
			visit("]", "3/3  note 2")
			if app.page != 2 {
				t.Fatalf("on page %d, want 3", app.page+1)
			}
			visit("]", "no annotations further on")
			visit("[", "2/3  note 1")
			visit("[", "1/3  note 0")
			visit("[", "no annotations further back")
		})
	}
}

func TestAnnotationList(t *testing.T) {
	app := annotationApp(t, []string{"one two three", "four five"}, []string{"six seven"})
	tokens(app, "v", "v", "e")
	openNoteHere(app)
	typeNote(t, app, "first note")
	tokens(app, "j", "0", "v", "e")
	app.runCommand(":annotate underline")
	app.placeCaret(caretPos{1, 0})
	tokens(app, "g", "n")
	typeNote(t, app, "icon")
	app.endCaret()

	tokens(app, "g", "a")
	view := app.activeUIView()
	if view == nil || view.id != annotationListID {
		t.Fatalf("no list: %q", app.message)
	}
	rowsAre := func(want ...string) {
		t.Helper()
		var got []string
		for _, row := range view.rows {
			got = append(got, row.key+"|"+row.text+"|"+row.secondary)
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("rows %q, want %q", got, want)
		}
	}
	rowsAre("p. 1|one|first note", "p. 1|four|", "p. 2|icon|")

	// Its keys are the bindings for what they do on the page.
	view.selected = 1
	app.runUIViewAction(view, "annotate")
	noteKey(app, sdl.Keycode7, 0)
	app.ignoreText = ""
	app.typeUIText("added")
	noteKey(app, sdl.KeycodeEscape, 0)
	if app.activeUIView() != view {
		t.Fatal("closing a note opened from the list did not go back to it")
	}
	rowsAre("p. 1|one|first note", "p. 1|four|added", "p. 2|icon|")
	app.runUIViewAction(view, "annotate")
	noteKey(app, sdl.Keycode2, 0)
	if app.activeUIView() != view || colorsOf(app, 0) != "Highlight #ffe066, Highlight #8ce99a" {
		t.Fatalf("changing one from the list: %q", colorsOf(app, 0))
	}
	app.runUIViewAction(view, "undo")
	app.runUIViewAction(view, "delete_annotation")
	rowsAre("p. 1|one|first note", "p. 2|icon|")
	app.runUIViewAction(view, "undo")
	rowsAre("p. 1|one|first note", "p. 1|four|added", "p. 2|icon|")

	// The query finds a note as well as the text it is about.
	app.setUIViewQuery(view, "first")
	if rows := view.visibleRows(); len(rows) != 1 || rows[0].text != "one" {
		t.Fatalf("searching for a note shows %+v", rows)
	}
	app.setUIViewQuery(view, "")
	view.selected = 2
	app.activateUIView(view)
	if app.activeUIView() != nil || app.page != 1 || app.listedAnnotation != nil {
		t.Fatalf("choosing a row: page %d, outlined %v", app.page+1, app.listedAnnotation)
	}
}

func TestAnnotationsEditedWhileTheyAreRead(t *testing.T) {
	app := annotationApp(t, []string{"one two"}, []string{"three"})
	before := map[int][]mupdf.Annotation{0: {{ID: 99, Note: "old"}}, 1: {{ID: 98, Note: "other"}}}
	tokens(app, "v", "v", "e")
	openNoteHere(app)
	typeNote(t, app, "new")
	app.annots.complete = false
	app.acceptAnnotations(before) // read before the edit, delivered after it
	if got := app.annotationsOn(0); len(got) != 1 || got[0].Note != "new" {
		t.Fatalf("an edit was lost to what was read before it: %+v", got)
	}
	if got := app.annotationsOn(1); len(got) != 1 {
		t.Fatalf("another page has %+v", got)
	}
}

func TestHoveringShowsANote(t *testing.T) {
	app := annotationApp(t, []string{"one two"})
	tokens(app, "v", "v", "e")
	openNoteHere(app)
	typeNote(t, app, "hovered")
	app.endCaret()
	app.config.NotePreview, app.config.LinkPreviewDelayMS = true, 0
	x, y, _ := app.pageScreenOrigin(0)
	minX, minY, maxX, maxY := app.quadScreenBounds(app.annotationsOn(0)[0].Quads[0], 0, x, y)
	app.hoverNote(float32(minX+maxX)/2, float32(minY+maxY)/2, false)
	app.revealNotePreview()
	if app.notePreview == nil || app.notePreview.view == nil || !app.notePreview.view.visible || app.activeModalUIView() != nil {
		t.Fatalf("no preview: %+v", app.notePreview)
	}
	view := app.notePreview.view
	app.hoverNote(float32(maxX)+200, float32(minY), false)
	if app.notePreview != nil || view.visible {
		t.Fatal("the preview stayed as the pointer left")
	}
}

func TestOnlyPDFsAreAnnotated(t *testing.T) {
	app := annotationApp(t, []string{"one"})
	path := filepath.Join(t.TempDir(), "plain.txt")
	if err := os.WriteFile(path, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := mupdf.Open(path, mupdf.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	pdf := app.doc
	defer func() { app.doc = pdf }()
	app.doc = doc
	for _, action := range []string{"annotate", "annotations", "next_annotation"} {
		app.message = ""
		if app.runAction(action); app.message != "only PDF documents can be annotated" {
			t.Fatalf("%s: %q", action, app.message)
		}
	}
}

func TestAnnotationsFromLua(t *testing.T) {
	path := testpdf.WritePages(t, []string{"one two", "three"}, []string{"four five"})
	configPath := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(configPath, []byte(`
changes = {}
onon.config:on("annotations_changed", function(e) changes[#changes + 1] = e.page end)`), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime, err := config.Open(configPath, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	app, err := New(path, runtime, 0, nil, NewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	app.winW, app.winH = 1000, 800
	if err := app.openInitialDocument(); err != nil {
		t.Fatal(err)
	}
	app.setKeyBindings(app.config.KeyBindings)
	tokens(app, "v", "v", "e")
	evalLua(t, app, `
local part = onon.document.selection().pages[1]
id = onon.document.add_annotation({page = part.page, type = "underline", quads = part.quads, color = "#ff8000", note = "a\nb"})
local all = onon.document.annotations()
assert(#all == 1)
local a = all[1]
assert(a.id == id and a.page == 1 and a.type == "underline" and a.text == "one" and a.note == "a\nb", a.text)
assert(a.color == "#ff8000" and #a.quads == 1 and a.quads[1].x1 > a.quads[1].x0 and a.bounds.y1 > a.bounds.y0)
assert(a.modified > 1700000000)

onon.document.edit_annotation(1, id, {note = "changed"})
a = onon.document.annotations(1)[1]
assert(a.note == "changed" and a.color == "#ff8000" and a.text == "one")
onon.document.edit_annotation(1, id, {color = "#0000ff"})
a = onon.document.annotations(1)[1]
assert(a.note == "changed" and a.color == "#0000ff" and a.type == "underline")
onon.document.edit_annotation(1, id, {type = "strikeout", color = "red"})
a = onon.document.annotations(1)[1]
assert(a.id == id and a.type == "strikeout" and a.color == "#e03131" and a.note == "changed")
assert(#onon.document.annotations(2) == 0)
-- One without a type or colour is a highlight in the last colour used.
second = onon.document.add_annotation({page = 2, quads = {{x0 = 70, y0 = 80, x1 = 95, y1 = 96}}})
all = onon.document.annotations()
assert(#all == 2 and all[2].page == 2 and all[2].type == "highlight" and all[2].color ~= nil and all[2].text == "four", all[2].text)`)
	if !app.unsaved {
		t.Fatal("not marked unsaved")
	}
	// Text kept for an annotation undone is not given for one after it.
	app.runAction("undo")
	evalLua(t, app, `
onon.document.add_annotation({page = 2, type = "strikeout", quads = {{x0 = 95, y0 = 80, x1 = 125, y1 = 96}}})
local a = onon.document.annotations(2)[1]
assert(a.type == "strikeout" and a.text == "five", a.text)
onon.document.delete_annotation(1, id)
assert(#onon.document.annotations(1) == 0)`)
	evalLua(t, app, `assert(table.concat(changes, ",") == "1,1,1,1,2,2,2,1", table.concat(changes, ","))`)

	for code, want := range map[string]string{
		`onon.document.annotations(9)`:                                                            "out of range",
		`onon.document.delete_annotation(1, 9999)`:                                                "",
		`onon.document.add_annotation({page = 1})`:                                                "expected quads",
		`onon.document.add_annotation({page = 1, quads = {{x0 = 1}}})`:                            "x0, y0, x1 and y1",
		`onon.document.add_annotation({page = 1, type = "ink", quads = {{x0=1,y0=1,x1=2,y1=2}}})`: "unknown type",
		`onon.document.edit_annotation(1, 1, {})`:                                                 "expected a type, note or color",
		`onon.document.edit_annotation(1, 1, {color = "no"})`:                                     "RRGGBB",
	} {
		if _, err := app.runtime.Eval(code); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", code, err, want)
		}
	}

	app.writeDocument("", false)
	evalLua(t, app, `loaded = nil; doc = onon.load_document(`+strconv.Quote(path)+`, function(r) loaded = r end)`)
	pollBackgroundUntil(t, app, func() bool { return luaHolds(app, "loaded ~= nil") })
	evalLua(t, app, `
local all = doc:annotations()
assert(#all == 1 and all[1].page == 2 and all[1].text == "five" and #doc:annotations(1) == 0)`)
}
