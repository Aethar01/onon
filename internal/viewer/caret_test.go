package viewer

import (
	"maps"
	"strings"
	"testing"

	"onon/internal/config"
	"onon/internal/mupdf"
	"onon/internal/testpdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// caretApp is an app showing pages, given each as its lines.
func caretApp(t testing.TB, pages ...[]string) *App {
	t.Helper()
	app := tabsApp(t, testpdf.WritePages(t, pages...))
	app.setKeyBindings(app.config.KeyBindings)
	return app
}

// tokens sends keys as bindings name them.
func tokens(app *App, names ...string) {
	for _, name := range names {
		if !app.handleRepeatableToken(name) && !app.handleCountToken(name) {
			app.pushToken(name)
		}
	}
	app.refreshStaleSelection()
}

func TestSelectFromTheKeyboard(t *testing.T) {
	page := []string{"one two, three", "four five six", "seven eight"}
	for _, tt := range []struct {
		name, keys, want string
	}{
		{"nothing until selecting", "v w", ""},
		{"a character", "v v", "o"},
		{"to the next word", "v v w", "one t"},
		{"to a word's end", "v v e", "one"},
		{"punctuation is a word", "v v 3 e", "one two,"},
		{"from further on", "v w v e", "two"},
		{"backwards takes in both ends", "v w e v b", "two"},
		{"to the end of the line", "v w v $", "two, three"},
		{"from its start", "v $ v 0", "one two, three"},
		{"down a line", "v v j", "one two, three\nf"},
		{"characters with a count", "v v 2 l", "one"},
		{"whole lines", "V", "one two, three"},
		{"more lines", "V j", "one two, three\nfour five six"},
		{"lines from characters", "v w v V", "one two, three"},
		{"the other end", "v w v e o b", "one two"},
		{"stopping", "v v w v", ""},
		{"to the end of the document", "v j j v G", "seven eight"},
		{"back to the start", "v j v g g", "one two, three\nf"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := caretApp(t, page)
			tokens(app, strings.Fields(tt.keys)...)
			if got := strings.TrimSpace(app.selectedText()); got != tt.want {
				t.Fatalf("%s selected %q, want %q", tt.keys, got, tt.want)
			}
		})
	}
}

func TestCaretKeysAreBindings(t *testing.T) {
	app := caretApp(t, []string{"one two three four"})
	bindings := maps.Clone(app.config.KeyBindings)
	bindings["<C-Right>"], bindings["zo"] = "next_word", "swap_ends"
	bindings["W"], bindings["visual w"] = "next_word", "word_end"
	bindings["bf"] = "help"
	app.setKeyBindings(bindings)
	tokens(app, "<C-Right>")
	if app.caret != nil || app.message == "" {
		t.Fatalf("without the caret: caret %v, message %q", app.caret, app.message)
	}
	tokens(app, "v", "v", "2", "<C-Right>", "w")
	if got := app.selectedText(); got != "one two three" {
		t.Fatalf("on other keys, next_word and word_end selected %q", got)
	}
	// b runs at once, though it also starts bf.
	tokens(app, "z", "o", "W", "o", "b")
	if got := app.selectedText(); got != "two t" || len(app.sequence) != 0 {
		t.Fatalf("after swap_ends selected %q, with %v pending", got, app.sequence)
	}
	if err := app.ExecuteAction("line_start"); err != nil {
		t.Fatal(err)
	}
	tokens(app)
	if got := app.selectedText(); got != "one t" {
		t.Fatalf("run from Lua, line_start selected %q", got)
	}
}

func TestKeysForVisualModeAreTheCaretsAlone(t *testing.T) {
	app := caretApp(t, []string{"one two three four"})
	tokens(app, "v", "v", "e")
	app.runAction("reset_zoom") // as :zoom reset does
	app.runAction("paste")      // as the menu bar does
	if app.caret.mode != caretSelecting || app.caret.at.char != len("one")-1 {
		t.Fatalf("a command's action was taken for the caret's: %+v", app.caret)
	}
	tokens(app, "o")
	if app.caret.at.char != 0 {
		t.Fatalf("o left the caret at %+v, not the other end", app.caret.at)
	}
	bindings := maps.Clone(app.config.KeyBindings)
	bindings["o"], bindings["visual zz"] = "next_word", "next_word"
	app.setKeyBindings(bindings)
	tokens(app, "o")
	if app.caret.at.char != len("one")-1 {
		t.Fatalf("o bound for every mode replaced the one for visual: %+v", app.caret.at)
	}
	tokens(app, "z", "z")
	if app.caret.at.char != len("one ") {
		t.Fatalf("a sequence for visual mode went to %+v", app.caret.at)
	}
	delete(bindings, "visual o")
	app.setKeyBindings(bindings)
	tokens(app, "o")
	if app.caret.at.char != len("one two ") {
		t.Fatalf("o without its binding for visual mode went to %+v", app.caret.at)
	}
	app.endCaret()
	if tokens(app, "z"); len(app.sequence) != 0 {
		t.Fatalf("without the caret, a sequence for visual mode is waited for: %q", app.sequence)
	}
}

func TestCaretCrossesPages(t *testing.T) {
	app := caretApp(t, []string{"first page"}, nil, []string{"third page"})
	tokens(app, "v", "w", "v", "w", "e")
	if got := app.selectedText(); got != "page\nthird" {
		t.Fatalf("selected %q across a page without text", got)
	}
	if app.caret.at.page != 2 || !app.posOnScreen(app.caret.at) {
		t.Fatalf("the caret is at %+v, which is off screen", app.caret.at)
	}
	tokens(app, "K")
	if app.caret.at != (caretPos{0, 0}) || !app.posOnScreen(app.caret.at) {
		t.Fatalf("the previous page put the caret at %+v", app.caret.at)
	}
}

func TestCaretKeepsItsColumn(t *testing.T) {
	app := caretApp(t, []string{"a long line of text", "ab", "a long line of text"})
	tokens(app, "v", "w", "w", "j")
	short := app.caret.at
	if app.charAt(short).Rune != 'b' {
		t.Fatalf("down a short line went to %q, want its last character", app.charAt(short).Rune)
	}
	tokens(app, "j")
	if text := app.caretPage(0); text.chars[app.caret.at.char].Rune != 'l' || text.lineOf(app.caret.at.char) != 2 {
		t.Fatalf("on the line after the caret is at %+v, not in the column it started from", app.caret.at)
	}
	tokens(app, "k", "k")
	if got := app.caret.at.char; got != len("a long ") {
		t.Fatalf("back up the caret is at character %d, want %d", got, len("a long "))
	}
}

func TestCaretStartsWhereTheOptionSays(t *testing.T) {
	lines := make([]string, 60)
	for i := range lines {
		lines[i] = "line " + strings.Repeat("x", i)
	}
	app := caretApp(t, lines)
	lineOf := func(start string) int {
		app.config.SelectTextStart = start
		app.endCaret()
		tokens(app, "v")
		if !app.posOnScreen(app.caret.at) {
			t.Fatalf("%s put the caret off screen, at %+v", start, app.caret.at)
		}
		return app.caretPage(0).lineOf(app.caret.at.char)
	}
	if got := lineOf("top"); got != 0 {
		t.Fatalf("top started on line %d", got)
	}
	x, y, _ := app.pageScreenOrigin(0)
	bounds := func(line int) (minY, maxY float64) {
		_, minY, _, maxY = app.quadScreenBounds(app.charAt(caretPos{0, app.caretPage(0).lines[line].first}).Quad(), 0, x, y)
		return minY, maxY
	}
	middle := lineOf("middle")
	_, h := app.viewportSize()
	if minY, maxY := bounds(middle); middle == 0 || minY-(maxY-minY) > float64(h)/2 || maxY+(maxY-minY) < float64(h)/2 {
		t.Fatalf("middle started on line %d, over %v to %v of a view %d high", middle, minY, maxY, h)
	}

	target := caretPos{0, app.caretPage(0).lines[3].first + 2}
	minX, minY, maxX, maxY := app.quadScreenBounds(app.charAt(target).Quad(), 0, x, y)
	app.pointer = sdl.FPoint{X: float32(minX+maxX) / 2, Y: float32(minY+maxY) / 2}
	if lineOf("pointer"); app.caret.at != target {
		t.Fatalf("pointer started at %+v, want %+v", app.caret.at, target)
	}
	app.pointer = sdl.FPoint{X: -50, Y: -50}
	if got := lineOf("pointer"); got != 0 {
		t.Fatalf("with the pointer off the page it started on line %d, want the top", got)
	}
}

func TestCaretStartsAtTheSearchMatch(t *testing.T) {
	app := caretApp(t, []string{"hay needle hay", "more hay", "a needle"})
	hits, err := searchPage(t, app.doc, 0, "needle")
	if err != nil || len(hits) != 2 {
		t.Fatalf("hits %v, %v", hits, err)
	}
	app.search.query, app.search.current = "needle", 0
	app.search.matches = map[int][]mupdf.SearchHit{0: hits}
	app.search.order = []searchHitRef{{0, 0}, {0, 1}}
	tokens(app, "v", "v", "e")
	if got := app.selectedText(); got != "needle" {
		t.Fatalf("selected %q, want the match", got)
	}
	tokens(app, "n")
	if got := app.selectedText(); got != "needle hay\nmore hay\na n" {
		t.Fatalf("the next match extended the selection to %q", got)
	}
}

func TestCaretEnds(t *testing.T) {
	for _, tt := range []struct {
		name string
		end  func(*App)
	}{
		{"closing twice", func(a *App) { a.runAction("close"); a.runAction("close") }},
		{"the overview", func(a *App) { a.runAction("overview") }},
		{"another document", func(a *App) {
			if err := a.openDocument(testpdf.Write(t, "other"), openDocumentOptions{}); err != nil {
				t.Fatal(err)
			}
		}},
		{"leaving the tab", func(a *App) { a.leaveTab() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := caretApp(t, []string{"some text"})
			tokens(app, "v", "v", "w")
			tt.end(app)
			if app.caret != nil {
				t.Fatal("the caret is still there")
			}
		})
	}

	app := caretApp(t, []string{"some text"})
	tokens(app, "v", "v", "e")
	app.runAction("annotate")
	if app.caret == nil || app.selectedText() != "some" || app.activeModalUIView() == nil {
		t.Fatalf("annotating: caret %v, selection %q; want the selection kept for the list", app.caret, app.selectedText())
	}
}

func TestClosingStopsSelectingFirst(t *testing.T) {
	for _, key := range []string{"v", "V", "<C-v>"} {
		app := caretApp(t, []string{"one two three"})
		tokens(app, "v", key, "w")
		at := app.caret.at
		tokens(app, "<Esc>")
		if app.caret == nil || app.caret.at != at || !app.selection.empty() {
			t.Fatalf("%s: caret %+v, selection %q; want the caret left at %+v with nothing selected", key, app.caret, app.selectedText(), at)
		}
		tokens(app, "v", "e")
		if got := app.selectedText(); got != "two" {
			t.Fatalf("%s: selecting again from there took %q", key, got)
		}
	}
}

func TestCaretNeedsTextOnScreen(t *testing.T) {
	app := tabsApp(t, testpdf.WriteImage(t))
	app.runAction("select_text")
	if app.caret != nil || app.message != "no text on screen" {
		t.Fatalf("caret %v, message %q", app.caret, app.message)
	}
}

func TestThemeDrawsThePageCursor(t *testing.T) {
	app := caretApp(t, []string{"alpha beta"})
	tokens(app, "v")
	surface := sdl.CreateSurface(int32(app.winW), int32(app.winH), sdl.PixelFormatRGBA32)
	defer sdl.DestroySurface(surface)
	renderer := sdl.CreateSoftwareRenderer(surface)
	defer sdl.DestroyRenderer(renderer)
	app.config.Theme.Elements[config.ElementPageCursor].Fill = config.Opt[config.Color]{V: config.Color{RGB: [3]uint8{255, 0, 0}, Alpha: 1}, Set: true}
	app.styles = nil
	app.drawCaret(renderer)
	at := app.caret.at
	x, y, _ := app.pageScreenOrigin(at.page)
	x0, y0, x1, y1 := app.quadScreenBounds(app.charAt(at).Quad(), at.page, x, y)
	got, err := readPixel(renderer, int32((x0+x1)/2), int32((y0+y1)/2))
	if err != nil {
		t.Fatal(err)
	}
	if want := [3]uint8{255, 0, 0}; got != want {
		t.Fatalf("cursor drawn in %v, want the theme's %v", got, want)
	}
}

func TestCaretKeepsTheTextOfPagesNearby(t *testing.T) {
	c := &caret{pages: map[int]*caretPage{}, lastPage: 30}
	for page := range 40 {
		c.pages[page] = &caretPage{chars: make([]mupdf.Character, 1)}
	}
	c.pages[99] = &caretPage{} // without text
	c.dropFarPages()
	if len(c.pages) != maxCaretPages+1 || c.pages[30] == nil || c.pages[23] == nil || c.pages[37] == nil || c.pages[0] != nil {
		t.Fatalf("kept %d pages", len(c.pages))
	}
}
