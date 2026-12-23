package viewer

import (
	"strings"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font/basicfont"
)

func TestLuaAsksInThePrompt(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
heard = {}
function ask(spec)
  onon.prompt(spec, function(text) heard[#heard + 1] = text or "nothing"; onon.message(table.concat(heard, ",")) end)
end
ask({ label = "Name", text = "ada", lines = true })`)
	if app.mode != modePrompt || app.inputPrefix() != " Name: " || app.input.Value != "ada" || app.promptName() != "prompt" {
		t.Fatalf("asked in mode %v: %q%q as %q", app.mode, app.inputPrefix(), app.input.Value, app.promptName())
	}
	app.newLine()
	if app.input.Value != "ada\n" || !app.promptPopped {
		t.Fatalf("a prompt of lines has %q, popped %t", app.input.Value, app.promptPopped)
	}
	app.commitInputMode()
	if app.message != "ada\n" || app.mode != modeNormal {
		t.Fatalf("answered with %q, leaving mode %v", app.message, app.mode)
	}

	// One asked in place of another closes it.
	evalLua(t, app, `heard = {}; ask({ label = "First" }); ask({ label = "Second", secret = true })`)
	if app.message != "nothing" || app.inputPrefix() != " Second: " || !app.inputMasked() {
		t.Fatalf("the first heard %q, and %q is open", app.message, app.inputPrefix())
	}
	app.closeActiveUI()
	if app.message != "nothing,nothing" || app.mode != modeNormal {
		t.Fatalf("closed with %q, leaving mode %v", app.message, app.mode)
	}
}

func TestLuaPromptsFollowOneAnother(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
function first() onon.prompt({ label = "First" }, function(text) if text then second() else first() end end) end
function second() onon.prompt({ label = "Second" }, function(text) error("no " .. text) end) end
first()`)
	app.closeActiveUI()
	if app.mode != modePrompt || app.inputPrefix() != " First: " {
		t.Fatalf("asked again on closing, mode %v shows %q", app.mode, app.inputPrefix())
	}
	app.commitInputMode()
	if app.mode != modePrompt || app.inputPrefix() != " Second: " {
		t.Fatalf("asked from the answer, mode %v shows %q", app.mode, app.inputPrefix())
	}
	app.input.Set("thanks")
	app.commitInputMode()
	if !strings.Contains(app.message, "no thanks") {
		t.Fatalf("the callback's error is not shown: %q", app.message)
	}
	// What opens in the prompt's place is not kept out by one asked again.
	evalLua(t, app, `first()`)
	app.closeAllUI()
	if app.mode != modeNormal || app.promptState.answer != nil {
		t.Fatalf("closing everything left mode %v", app.mode)
	}
}

func TestLuaPromptOverItsView(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `
view = onon.ui.create({ title = "People", rows = { "ada" }, on_key = function(key)
  if key == "r" then onon.prompt({ label = "Rename" }, function(text) onon.message("now " .. text) end) return true end
end })
view:show()`)
	view := app.activeUIView()
	app.handleSDLKeyDown(keyDown(sdl.KeycodeR, 0))
	if app.mode != modePrompt || !view.visible || app.ignoreText != "r" {
		t.Fatalf("asked over a view: mode %v, view shown %t, ignoring %q", app.mode, view.visible, app.ignoreText)
	}
	app.input.Set("grace")
	app.commitInputMode()
	if app.message != "now grace" || app.activeUIView() != view {
		t.Fatalf("answered with %q, the view shown: %t", app.message, view.visible)
	}
}

func TestReloadingDropsLuasPrompt(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	evalLua(t, app, `onon.prompt({ label = "Old" }, function() onon.message("heard") end)`)
	app.reloadConfig()
	if app.mode != modeNormal || app.message == "heard" {
		t.Fatalf("after a reload, mode %v, message %q", app.mode, app.message)
	}
	app.askPrompt("onon's own", "", func(string) {})
	app.reloadConfig()
	if app.mode != modePrompt {
		t.Fatal("a reload closed a prompt of onon's own")
	}
}
