package viewer

import (
	"strings"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font/basicfont"
)

func lineTexts(lines []textLine) string {
	texts := make([]string, len(lines))
	for i, ln := range lines {
		texts[i] = ln.text
	}
	return strings.Join(texts, "|")
}

func TestLayoutLinesWrapAndKeepEveryRune(t *testing.T) {
	face := basicfont.Face7x13 // 7 pixels a character
	lines := layoutLines(nil, face, "hello world foo\nabcdefghijklmnop", 77, true)
	if got, want := lineTexts(lines), "hello world |foo|abcdefghijk|lmnop"; got != want {
		t.Fatalf("lines %q, want %q", got, want)
	}
	// The lines hold every rune once, a newline between paragraphs.
	next := 0
	for _, ln := range lines {
		if ln.start != next && ln.start != next+1 {
			t.Fatalf("line %q starts at %d after %d", ln.text, ln.start, next)
		}
		next = ln.end
	}
	if next != len([]rune("hello world foo\nabcdefghijklmnop")) {
		t.Fatalf("lines end at %d", next)
	}
	if got := lineTexts(layoutLines(nil, face, "one\n\nthree", 100, true)); got != "one||three" {
		t.Fatalf("an empty paragraph is not a line: %q", got)
	}
}

func TestTextLayoutMovesByLine(t *testing.T) {
	face := basicfont.Face7x13
	l := textLayout{face: face, lines: layoutLines(nil, face, "abcdef\nxy\nlonger line", 200, true), lineHeight: 13}
	if got := l.moveLines(4, 1); got != 9 {
		t.Fatalf("down from column 4 of a long line to a short one = %d, want its end, 9", got)
	}
	if got := l.moveLines(12, -1); got != 9 {
		t.Fatalf("up from column 2 of the third line = %d, want 9", got)
	}
	if got := l.moveLines(2, -1); got != 0 {
		t.Fatalf("up from the first line = %d, want the start", got)
	}
	if got := l.runeAt(3*7+1, 13+2); got != 9 {
		t.Fatalf("the pointer on the second line, past its end = %d, want its end, 9", got)
	}
}

func TestMultilineFieldTakesNewlinesAndLines(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
view = onon.ui.create({
  draw = function(canvas, box) canvas:input("note", 0, 0, box.w, { lines = 3 }) end,
  on_submit = function(text) onon.message("submit " .. text) end,
})
view:show()`)
	view := app.activeUIView()
	drawLuaView(t, app, view)
	app.typeUIText("one")
	app.sequenceLookup = map[string]string{"<S-CR>": "new_line"}
	app.viewKey(view, keyDown(sdl.KeycodeReturn, sdl.KeymodShift))
	app.typeUIText("two")
	f := view.fields["note"]
	if f.input.Value != "one\ntwo" {
		t.Fatalf("Shift-Enter in a field of lines typed %q", f.input.Value)
	}
	drawLuaView(t, app, view) // lay out what was typed
	app.viewKey(view, keyDown(sdl.KeycodeUp, 0))
	if f.input.Cursor != 3 {
		t.Fatalf("Up moved to %d, want the end of the first line, 3", f.input.Cursor)
	}
	app.viewKey(view, keyDown(sdl.KeycodeReturn, 0))
	if app.message != "submit one\ntwo" {
		t.Fatalf("Enter: %q", app.message)
	}
	// With nothing to submit to, Enter is a new line too.
	view.onSubmit = nil
	app.viewKey(view, keyDown(sdl.KeycodeReturn, 0))
	if f.input.Value != "one\n\ntwo" {
		t.Fatalf("Enter with no on_submit typed %q", f.input.Value)
	}
}

func TestFieldDragSelects(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
view = onon.ui.create({ draw = function(canvas, box) canvas:input("name", 0, 0, box.w) end })
view:set_field("name", "abcdefgh")
view:show()`)
	view := app.activeUIView()
	drawLuaView(t, app, view)
	f := view.fields["name"]
	at := func(i int) float32 { x, _ := f.layout.at(i); return x }
	y := f.layout.y + 2
	app.viewMouseButton(view, &sdl.MouseButtonEvent{Type: sdl.EventMouseButtonDown, Button: uint8(sdl.ButtonLeft), X: at(2), Y: y})
	app.viewMouseMotion(view, &sdl.MouseMotionEvent{X: at(5), Y: y, State: sdl.ButtonLMask})
	// The selection follows the pointer as it drags, not only on release.
	if text, _ := f.input.SelectedText(); text != "cde" {
		t.Fatalf("mid-drag the field selected %q, want cde", text)
	}
	app.viewMouseButton(view, &sdl.MouseButtonEvent{Type: sdl.EventMouseButtonUp, Button: uint8(sdl.ButtonLeft), X: at(6), Y: y})
	if text, _ := f.input.SelectedText(); text != "cdef" || f.input.MouseSelecting {
		t.Fatalf("dragged across the field selected %q, still selecting %v", text, f.input.MouseSelecting)
	}
}

func TestCompositionShowsAtTheCursor(t *testing.T) {
	app := luaUITestApp(t, "")
	evalLua(t, app, `onon.ui.create({ prompt = "Find", rows = { "a" } }):show()`)
	view := app.activeUIView()
	app.typeUIText("ab")
	view.promptInput.Cursor = 1
	app.composition = "に"
	if shown, start, n := app.compose(&view.promptInput, view.promptInput.Value); shown != "aにb" || start != 1 || n != 1 {
		t.Fatalf("composing shows %q from %d for %d", shown, start, n)
	}
	// Only the text typed into shows it.
	other := textInput{Value: "zz"}
	if shown, _, _ := app.compose(&other, other.Value); shown != "zz" {
		t.Fatalf("another input shows the composition: %q", shown)
	}
	if maskText("abc") != "•••" {
		t.Fatalf("mask = %q", maskText("abc"))
	}
}

func TestStatusPromptLaysOutItsComposition(t *testing.T) {
	app := testStyleApp("bar")
	app.mode = modeCommand
	app.input.Set("ab")
	app.input.Cursor = 1
	app.composition = "xyz"
	layout := app.promptTextLayout(app.promptLayout())
	if got := layout.lines[0].text; got != "axyzb" {
		t.Fatalf("the prompt is laid out as %q, want its composition in it", got)
	}
	x0, _ := layout.at(1)
	x1, _ := layout.at(4)
	if x1-x0 != float32(measureText(app.fontFace, "xyz")) {
		t.Fatalf("the composition's underline spans %v, want the composition's width", x1-x0)
	}
}

func TestSecretFieldsAreNotCopied(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
view = onon.ui.create({ draw = function(canvas, box) canvas:input("pw", 0, 0, box.w, { secret = true }) end })
view:set_field("pw", "hunter2")
view:show()`)
	view := app.activeUIView()
	drawLuaView(t, app, view)
	view.fields["pw"].input.SelectAll()
	app.message = ""
	if !app.copyActiveTextInputToClipboard() || !app.cutActiveTextInputToClipboard() {
		t.Fatal("copy and cut in a password field were left to the document")
	}
	if app.message != "" || view.fields["pw"].input.Value != "hunter2" {
		t.Fatalf("a password was copied or cut: message %q, text %q", app.message, view.fields["pw"].input.Value)
	}
}

func TestTextInputAreaIsInWindowCoordinates(t *testing.T) {
	if got := textInputArea(200, 100, 26, 2); got != (sdl.Rect{X: 100, Y: 50, W: 1, H: 13}) {
		t.Fatalf("the cursor at 200,100 on a 2x screen is told as %+v", got)
	}
	if got := textInputArea(200, 100, 26, 0); got != (sdl.Rect{X: 200, Y: 100, W: 1, H: 26}) {
		t.Fatalf("an unknown density is taken as 1: %+v", got)
	}
}

func TestLinesThatWrapKeepTheCursorOnThem(t *testing.T) {
	// Seven pixels a rune: "one two " and "three" on one line, "four" ended.
	face := basicfont.Face7x13
	l := textLayout{}.relaid(face, "one two three\nfour", 8*7, true)
	if len(l.lines) != 3 || !l.wraps(0) || l.wraps(1) || l.wraps(2) {
		t.Fatalf("laid out as %+v", l.lines)
	}
	for _, tt := range []struct{ name, got, want any }{
		{"end of a line that wraps", l.lineEnd(0), 7},
		{"end of one that ends", l.lineEnd(1), 13},
		{"up from the end of three", l.moveLines(13, -1), 5},
		{"a press past the first line", l.runeAt(500, 5), 7},
		{"a press past the second", l.runeAt(500, float32(l.lineHeight)+5), 13},
	} {
		if tt.got != tt.want {
			t.Errorf("%v is %v, want %v", tt.name, tt.got, tt.want)
		}
	}
	// Selected text covers all of a line it goes on past.
	if x := l.xOn(0, l.lines[0].end); x != 8*7 {
		t.Errorf("the first line ends at %v, want 56", x)
	}
}

func TestShiftEnterInOneLineIsTheViews(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
onon.ui.create({ prompt = "Open", on_key = function(key) onon.message("key " .. key) return true end }):show()`)
	view := app.activeUIView()
	app.sequenceLookup = map[string]string{"<S-CR>": "new_line"}
	app.viewKey(view, keyDown(sdl.KeycodeReturn, sdl.KeymodShift))
	if app.message != "key <S-CR>" {
		t.Fatalf("on_key heard %q", app.message)
	}
}
