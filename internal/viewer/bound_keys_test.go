package viewer

import (
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// What onon reads keys for beside the page goes by their bindings, so a key
// taken off an action no longer does it, and one put on it does.

func TestListKeysAreBindings(t *testing.T) {
	list := func(t *testing.T, modal bool) (*App, *uiView) {
		app := testLayoutApp(1)
		app.winW, app.winH = 1000, 800
		app.setKeyBindings(map[string]string{
			"<C-n>": "scroll_down", "<Down>": "scroll_up", "<C-c>": "close", "<C-y>": "confirm", "/": "search_prompt", "x": "close",
		})
		view := &uiView{id: "test:list", owner: "test", modal: modal, searchable: true}
		app.setUIViewRows(view, []uiRow{{index: 0, text: "a"}, {index: 1, text: "b"}, {index: 2, text: "xc"}})
		app.showUIView(view)
		app.focusUIView(view, true)
		return app, view
	}
	ctrl := func(key sdl.Keycode) *sdl.KeyboardEvent { return keyDown(key, sdl.KeymodCtrl) }

	app, view := list(t, true)
	app.viewKey(view, ctrl(sdl.KeycodeN))
	app.viewKey(view, ctrl(sdl.KeycodeN))
	app.viewKey(view, keyDown(sdl.KeycodeDown, 0))
	if view.selected != 1 {
		t.Fatalf("selected %d, want 1: twice down on <C-n>, and up on <Down>", view.selected)
	}

	search := func(end *sdl.KeyboardEvent) {
		view.searching = true
		app.setUIViewQuery(view, "x")
		app.viewKey(view, keyDown(sdl.KeycodeEscape, 0))
		app.viewKey(view, keyDown(sdl.KeycodeReturn, 0))
		app.viewKey(view, keyDown(sdl.KeycodeX, 0))
		if !view.searching || !view.visible {
			t.Fatal("a key that is unbound, or types, ended the search")
		}
		app.viewKey(view, end)
	}
	if search(ctrl(sdl.KeycodeY)); view.searching || view.query != "x" {
		t.Fatalf("confirm left searching %v with %q", view.searching, view.query)
	}
	if search(ctrl(sdl.KeycodeC)); view.searching || view.query != "" || !view.visible {
		t.Fatalf("close left searching %v with %q", view.searching, view.query)
	}

	app, view = list(t, false)
	app.viewKey(view, keyDown(sdl.KeycodeEscape, 0))
	if app.keyView() != view {
		t.Fatal("Escape, unbound, took the keys from a panel")
	}
	app.viewKey(view, ctrl(sdl.KeycodeC))
	if app.keyView() == view || !view.visible {
		t.Fatal("close did not give a panel's keys back, leaving it open")
	}
}

func TestHintAndMarkKeysAreBindings(t *testing.T) {
	app := testLayoutApp(1)
	app.setKeyBindings(map[string]string{"<C-c>": "close", "a": "close"})
	hints := func() *hintState { return &hintState{hints: []linkHint{{label: "aa"}, {label: "ab"}}} }
	app.hints = hints()
	app.handleHintToken("<Esc>")
	app.handleHintToken("a")
	if app.hints == nil || app.hints.typed != "a" {
		t.Fatalf("hints %+v, want them kept, with a label's letter typed", app.hints)
	}
	if app.handleHintToken("<C-c>"); app.hints != nil {
		t.Fatal("close did not cancel the hints")
	}

	app.pendingMark = "set"
	if app.handleMarkToken("<C-c>"); app.pendingMark != "" || app.message != "" {
		t.Fatalf("close left mark %q, message %q", app.pendingMark, app.message)
	}
	app.pendingMark = "set"
	if app.handleMarkToken("a"); app.message == "" {
		t.Fatal("a mark's letter bound to close cancelled it")
	}
}
