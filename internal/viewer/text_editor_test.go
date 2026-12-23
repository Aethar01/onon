package viewer

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font/basicfont"
)

// endingEditor is an editor that ends at once, as a command that opens one
// already running does.
func endingEditor() string { return `"` + os.Args[0] + `" -test.run=^$` }

func waitForText(t *testing.T, app *App, input *textInput, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); input.Value != want; time.Sleep(5 * time.Millisecond) {
		app.pollTextEditor()
		if time.Now().After(deadline) {
			t.Fatalf("the text is %q, want %q (%s)", input.Value, want, app.message)
		}
	}
}

func TestPromptIsEditedInAnEditor(t *testing.T) {
	app := annotationApp(t, []string{"one two three"})
	app.config.Editor = endingEditor()
	tokens(app, "v", "v", "e", "gn")
	app.editInput(func(input *textInput) { input.InsertText("draft") })
	noteKey(app, sdl.KeycodeG, sdl.KeymodCtrl)
	if app.textEditor == nil || app.mode != modePrompt {
		t.Fatalf("Ctrl-G opened no editor, in mode %v: %q", app.mode, app.message)
	}
	path := app.textEditor.path
	if data, _ := os.ReadFile(path); string(data) != "draft" {
		t.Fatalf("the editor has %q", data)
	}
	for text, want := range map[string]string{"\ufeffone\r\ntwo\r\n": "one\ntwo", "again\n": "again"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		waitForText(t, app, &app.input, want)
	}
	app.input.Set("one\ntwo")
	noteKey(app, sdl.KeycodeReturn, 0)
	wantNotes(t, app, 0, "Highlight:one\ntwo")
	if _, err := os.Stat(filepath.Dir(path)); app.textEditor != nil || !os.IsNotExist(err) {
		t.Fatalf("the text's file is still there: %v", err)
	}
}

func TestEditorsWaitForModifiersToBeLetGo(t *testing.T) {
	held, was := true, modifiersHeld
	modifiersHeld = func() bool { return held }
	t.Cleanup(func() { modifiersHeld = was })
	app := testStyleApp("bar")
	app.config.Editor = endingEditor()
	t.Cleanup(app.closeTextEditor)
	app.askNote("text", false, func(string) error { return nil })
	app.editInEditor()
	if app.pollTextEditor(); app.textEditor != nil {
		t.Fatal("an editor started with a modifier held")
	}
	held = false
	if app.pollTextEditor(); app.textEditor == nil {
		t.Fatalf("no editor started once it was let go: %q", app.message)
	}

	// Closing the prompt first forgets it.
	held = true
	app.editInEditor()
	app.closeActiveUI()
	held = false
	if app.pollTextEditor(); app.textEditor != nil || app.message != "" {
		t.Fatalf("an editor started for a prompt closed: %q", app.message)
	}
}

func TestFieldIsEditedInAnEditor(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	app.config.Editor = endingEditor()
	evalLua(t, app, `
view = onon.ui.create({
  draw = function(canvas, box) canvas:input("note", 0, 0, box.w, { lines = 3 }) end,
  on_input = function(text) onon.message("heard " .. text) end,
})
view:show()`)
	view := app.activeUIView()
	drawLuaView(t, app, view)
	app.sequenceLookup = map[string]string{"<C-g>": "goto_page_prompt", "insert <C-g>": "edit_in_editor"}
	app.viewKey(view, keyDown(sdl.KeycodeG, sdl.KeymodCtrl))
	if app.textEditor == nil {
		t.Fatalf("Ctrl-G opened no editor: %q", app.message)
	}
	if err := os.WriteFile(app.textEditor.path, []byte("typed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForText(t, app, &view.fields["note"].input, "typed")
	if app.message != "heard typed" {
		t.Fatalf("on_input heard %q", app.message)
	}
	app.closeUIView(view, false)
	if app.pollTextEditor(); app.textEditor != nil {
		t.Fatal("the editor outlived the view")
	}
}

func TestSecretsAndMissingEditorsOpenNothing(t *testing.T) {
	app := testStyleApp("bar")
	app.config.Editor = "onon-no-such-editor"
	app.askPrompt("Key", "hidden", func(string) {})
	app.promptState.masked = true
	app.editInEditor()
	if app.message != "" || app.textEditor != nil {
		t.Fatalf("a secret went to an editor: %q", app.message)
	}
	app.promptState.masked = false
	app.editInEditor()
	if app.message == "" || app.textEditor != nil {
		t.Fatal("a missing editor was not reported")
	}
}

func TestEditorCommands(t *testing.T) {
	for command, want := range map[string][]string{
		"code --wait":                  {"code", "--wait", "/tmp/a b"},
		"term -e  nvim {file}":         {"term", "-e", "nvim", "/tmp/a b"},
		`"/My Apps/ed" 'x y' f={file}`: {"/My Apps/ed", "x y", "f=/tmp/a b"},
		`C:\bin\ed.exe ""`:             {`C:\bin\ed.exe`, "", "/tmp/a b"},
		" ":                            nil,
	} {
		if got := commandArgs(command, "/tmp/a b"); !slices.Equal(got, want) {
			t.Errorf("%s is %q, want %q", command, got, want)
		}
	}
	// Without one it is the system's text editor, whatever $EDITOR says.
	t.Setenv("EDITOR", "vi")
	if args := editorCommand("", "f").Args; args[0] == "vi" || args[len(args)-1] != "f" {
		t.Errorf("no editor set runs %q", args)
	}
}

// TestFailingEditor is not a test but the editor of the one below, which
// saves and then fails.
func TestFailingEditor(t *testing.T) {
	if os.Getenv("ONON_TEST_EDITOR") == "" {
		t.Skip("run as an editor")
	}
	_ = os.WriteFile(flag.Arg(0), []byte("saved\n"), 0o600)
	os.Exit(1)
}

func TestTextSavedByAnEditorThatFailsIsKept(t *testing.T) {
	t.Setenv("ONON_TEST_EDITOR", "1")
	app := testStyleApp("bar")
	app.config.Editor = `"` + os.Args[0] + `" -test.run=^TestFailingEditor$`
	app.askNote("draft", false, func(string) error { return nil })
	app.editInEditor()
	waitForText(t, app, &app.input, "saved")
	for deadline := time.Now().Add(5 * time.Second); app.textEditor != nil; time.Sleep(5 * time.Millisecond) {
		if app.pollTextEditor(); time.Now().After(deadline) {
			t.Fatal("the editor that failed is still followed")
		}
	}
	if app.message == "" {
		t.Fatal("the editor's failure was not reported")
	}
}

func TestOneLineTakesAnEditorsLinesAsOne(t *testing.T) {
	app := testStyleApp("bar")
	app.config.Editor = endingEditor()
	app.mode = modeSearch
	app.input.Set("one")
	app.editInEditor()
	t.Cleanup(app.closeTextEditor)
	if err := os.WriteFile(app.textEditor.path, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForText(t, app, &app.input, "one two")
}

func TestEditorOfARowEndsWithItsEdit(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	app.config.Editor = endingEditor()
	evalLua(t, app, `
view = onon.ui.create({
  rows = { { id = "a", text = "A", secondary = "1", edit = true }, { id = "b", text = "B", secondary = "2", edit = true } },
  on_input = function(text, id) onon.message("heard " .. id .. "=" .. text) end,
})
view:show()
view:edit_row(1)`)
	view := app.activeUIView()
	app.editInEditor()
	if app.textEditor == nil {
		t.Fatalf("no editor for a row: %q", app.message)
	}
	if err := os.WriteFile(app.textEditor.path, []byte("late"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.finishRowEdit(view, false)
	evalLua(t, app, `view:edit_row(2)`)
	if app.pollTextEditor(); app.textEditor != nil || app.message != "" {
		t.Fatalf("row b has the editor of row a: %q", app.message)
	}
}

func TestHeldKeyOpensOneEditor(t *testing.T) {
	app := luaUITestApp(t, "")
	app.fontFace = basicfont.Face7x13
	app.config.Editor = endingEditor()
	evalLua(t, app, `onon.ui.create({ prompt = "Open" }):show()`)
	view := app.activeUIView()
	app.sequenceLookup = map[string]string{"<F4>": "edit_in_editor"}
	app.viewKey(view, keyDown(sdl.KeycodeF4, 0))
	first := app.textEditor
	t.Cleanup(app.closeTextEditor)
	held := keyDown(sdl.KeycodeF4, 0)
	held.Repeat = true
	app.viewKey(view, held)
	if first == nil || app.textEditor != first {
		t.Fatal("holding the key opened another editor")
	}
}
