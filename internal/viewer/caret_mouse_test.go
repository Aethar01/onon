package viewer

import (
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func TestSelectTextGoesOnFromTheMouse(t *testing.T) {
	line := "one two three four"
	for _, tt := range []struct {
		name     string
		from, to int // characters of the first line
		clicks   uint8
		selected string
		keys     []string
		want     string
	}{
		{"a drag", 4, 6, 1, "two", []string{"v", "e"}, "two three"},
		{"a drag back", 12, 4, 1, "two three", []string{"v", "b"}, "one two three"},
		{"its other end", 4, 6, 1, "two", []string{"v", "o", "b"}, "one two"},
		{"a double click", 5, 5, 2, "two", []string{"v", "l", "l"}, "two t"},
		{"a triple click, for the paragraph", 5, 5, 3, line + "\nsecond line", []string{"V", "k"}, line},
		{"another way of selecting", 4, 6, 1, "two", []string{"V"}, line},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := caretApp(t, []string{line, "second line"})
			app.config.MouseTextSelect, app.config.CopyOnSelect = true, false
			tokens(app, "v")
			x, y, _ := app.pageScreenOrigin(0)
			at := func(char int) (float32, float32) {
				minX, minY, maxX, maxY := app.quadScreenBounds(app.charAt(caretPos{0, char}).Quad(), 0, x, y)
				return float32(minX+maxX) / 2, float32(minY+maxY) / 2
			}
			fromX, fromY := at(tt.from)
			toX, toY := at(tt.to)
			if tt.from < tt.to { // past the middle, which takes the character in
				toX++
				fromX--
			} else if tt.from > tt.to {
				toX--
				fromX++
			}
			app.endCaret()
			scrollY := app.scrollY

			button := func(kind sdl.EventType, x, y float32) {
				app.handleSDLMouseButton(&sdl.MouseButtonEvent{Type: kind, Button: uint8(sdl.ButtonLeft), Clicks: tt.clicks, X: x, Y: y})
			}
			button(sdl.EventMouseButtonDown, fromX, fromY)
			if tt.from != tt.to {
				app.handleSDLMouseMotion(&sdl.MouseMotionEvent{State: sdl.ButtonLMask, X: toX, Y: toY})
			}
			app.refreshStaleSelection() // as the event loop does before an event
			button(sdl.EventMouseButtonUp, toX, toY)
			if app.caret != nil || app.selection.text != tt.selected {
				t.Fatalf("the mouse selected %q with caret %+v, want %q and none", app.selection.text, app.caret, tt.selected)
			}
			// Until then the keys are the page's.
			if app.runAction("scroll_down"); app.caret != nil || app.selection.text != tt.selected {
				t.Fatalf("scrolling left %q with caret %+v", app.selection.text, app.caret)
			}
			app.cancelSmoothScroll()
			app.scrollY = scrollY
			tokens(app, tt.keys...)
			if app.selection.text != tt.want {
				t.Fatalf("%v took it to %q, want %q", tt.keys, app.selection.text, tt.want)
			}
			tokens(app, "<Esc>")
			if app.caret == nil || !app.selection.empty() {
				t.Fatal("close did not go back to the cursor")
			}

			// A click alone selects nothing, and puts the cursor away.
			tt.clicks = 1
			button(sdl.EventMouseButtonDown, fromX, fromY)
			button(sdl.EventMouseButtonUp, fromX, fromY)
			if app.caret != nil || !app.selection.empty() {
				t.Fatalf("a click left caret %+v, selection %q", app.caret, app.selection.text)
			}
		})
	}
}

func TestSelectTextLeavesAMouseSelectionOffScreen(t *testing.T) {
	lines := make([]string, 60)
	for i := range lines {
		lines[i] = "line"
	}
	app := caretApp(t, lines, lines, lines)
	tokens(app, "v", "v", "e")
	app.endCaret() // which leaves the selection, as the mouse does
	app.alignPageToAnchor(2)
	tokens(app, "v")
	if app.caret == nil || app.caret.at.page == 0 || !app.posOnScreen(app.caret.at) || app.caret.mode != caretMoving || !app.selection.empty() {
		t.Fatalf("caret %+v, selection %q; want a new cursor on screen", app.caret, app.selection.text)
	}
}
