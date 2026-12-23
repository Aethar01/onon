package viewer

import (
	"strings"
	"testing"

	"onon/internal/config"
	"onon/internal/mupdf"
	"onon/internal/testpdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func TestShiftEnterTakesANoteOutOfTheBar(t *testing.T) {
	app := annotationApp(t, []string{"one two three"})
	tokens(app, "v", "v", "e", "gn")
	app.ignoreText = ""
	app.editInput(func(input *textInput) { input.InsertText("first") })
	if !app.promptInBar() {
		t.Fatal("a note did not start in the status bar")
	}
	noteKey(app, sdl.KeycodeReturn, sdl.KeymodShift)
	app.editInput(func(input *textInput) { input.InsertText("second") })
	if app.promptInBar() || app.input.Value != "first\nsecond" {
		t.Fatalf("after Shift-Enter in the bar %v, with %q", app.promptInBar(), app.input.Value)
	}
	p := app.promptLayout()
	if p.lines != 3 || p.box.Y+p.box.H/2 < float32(app.winH)/2-20 || p.box.Y+p.box.H/2 > float32(app.winH)/2+20 {
		t.Fatalf("the box is %+v, want three lines in the middle", p)
	}

	noteKey(app, sdl.KeycodeUp, 0)
	if app.input.Cursor != 5 {
		t.Fatalf("Up went to %d, want the first line's end, 5", app.input.Cursor)
	}
	noteKey(app, sdl.KeycodeHome, 0)
	if app.input.Cursor != 0 {
		t.Fatalf("Home went to %d", app.input.Cursor)
	}
	noteKey(app, sdl.KeycodeReturn, 0)
	if app.mode != modeNormal || app.promptPopped {
		t.Fatal("Enter left the note open")
	}
	wantNotes(t, app, 0, "Highlight:first\nsecond")

	// A note that has lines opens with them.
	app.askNote("a\nb", false, func(string) error { return nil })
	if app.promptInBar() {
		t.Fatal("a note of two lines opened in the bar")
	}
	app.closeActiveUI()
	if app.promptPopped || app.promptInBar() {
		t.Fatal("the note closed is still open")
	}
}

func TestPromptBoxGrowsWithItsText(t *testing.T) {
	app := testStyleApp("bar")
	app.askNote("short", false, func(string) error { return nil })
	app.expandPrompt()
	few := app.promptLayout()
	app.input.Set(strings.Repeat("a line of words that wraps in the box ", 6))
	more := app.promptLayout()
	app.input.Set(strings.Repeat("line\n", 200))
	most := app.promptLayout()
	if few.lines != 3 || more.lines <= few.lines || more.box.H <= few.box.H || most.box.H > float32(app.winH)*0.6 {
		t.Fatalf("lines %d, %d, %d in %v, %v, %v", few.lines, more.lines, most.lines, few.box, more.box, most.box)
	}
	// Text pressed is where the cursor goes.
	app.input.Set("one\ntwo")
	app.promptLayout()
	app.promptText.x, app.promptText.y = 200, 100
	box := app.promptLayout().box
	if pos, ok := app.inputPositionAt(200+14, float64(box.Y)+1, false); !ok || pos < 0 {
		t.Fatalf("a press in the box = %d, %v", pos, ok)
	}
	app.input.Set("one line")
	app.expandPrompt()
	if !app.promptInBar() {
		t.Fatal("the box did not go back in the bar")
	}
}

func TestPromptsOfOneLineTakeNoNewLine(t *testing.T) {
	app := testStyleApp("bar")
	app.askPrompt("Password", "ab", func(string) {})
	app.newLine()
	app.expandPrompt()
	if app.input.Value != "ab" || !app.promptInBar() {
		t.Fatalf("a prompt of one line has %q, in the bar %v", app.input.Value, app.promptInBar())
	}
}

func TestNotesSitWhereTheOptionSays(t *testing.T) {
	app := testStyleApp("bar")
	ask := func() promptLayout {
		app.askNote("", false, func(string) error { return nil })
		return app.promptLayout()
	}
	app.config.Prompts = map[string]config.PromptPlacement{"prompt": {Anchor: "top"}}
	if p := ask(); p.inBar || p.box.Y > 50 {
		t.Fatalf("without a place of its own a note is at %+v, want prompt's", p)
	}
	app.config.Prompts["note"] = config.PromptPlacement{}
	if p := ask(); !p.inBar {
		t.Fatalf("a note is at %+v, want the bar", p)
	}
	app.config.Prompts["note"] = config.PromptPlacement{Anchor: "bottom"}
	if p := ask(); p.inBar || p.lines != 3 || p.box.Y < 400 {
		t.Fatalf("a note is at %+v, want three lines at the bottom", p)
	}
}

func TestFieldOfLinesTakesThem(t *testing.T) {
	field := func(flags string) *App {
		doc, err := mupdf.Open(testpdf.WriteObjects(t, []string{
			"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/DA(/Helv 12 Tf 0 g)/DR<</Font<</Helv 5 0 R>>>>>>>>",
			"<</Type/Pages/Kids[3 0 R]/Count 1>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Annots[4 0 R]>>",
			"<</Type/Annot/Subtype/Widget/FT/Tx" + flags + "/T(name)/V(a\\rb)/Rect[100 600 300 720]/P 3 0 R/DA(/Helv 12 Tf 0 g)/F 4>>",
			"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
		}), mupdf.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(doc.Close)
		app := testLayoutApp(1)
		app.doc = doc
		info, _ := doc.PageInfo(0)
		app.pageMetrics[0] = newPageMetrics(info)
		app.recomputeLayout(1000, 1000)
		x, y, _ := app.pageScreenOrigin(0)
		if !app.clickFormField(x+150*app.scale, y+100*app.scale) {
			t.Fatal("no field")
		}
		return app
	}
	app := field("/Ff 4096")
	if app.input.Value != "a\nb" || !app.promptOfLines() {
		t.Fatalf("the field opened with %q, in lines %v", app.input.Value, app.promptOfLines())
	}
	app.newLine()
	app.commitInputMode()
	if w, _, _ := app.doc.WidgetAt(0, mupdf.Point{X: 150, Y: 100}); w.Value != "a\nb\n" {
		t.Fatalf("the field has %q", w.Value)
	}
	if app = field(""); app.promptOfLines() {
		t.Fatal("a field of one line opened in a box")
	}
}
