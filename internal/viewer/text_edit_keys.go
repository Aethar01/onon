package viewer

import (
	"runtime"

	"onon/internal/keys"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// While a prompt is open, the keys here edit its text before any binding
// of theirs runs. Every system has textEditKeys; a system's text fields
// have keys of their own, added from platformTextEditKeys there, as
// actions.Platforms adds a system's bindings.

// textEdit is an edit a key makes to the prompt's text.
type textEdit func(*App)

func editing(edit func(*textInput)) textEdit {
	return func(a *App) { a.editInput(edit) }
}

var (
	moveLeft        = editing(func(t *textInput) { t.Move(-1) })
	moveRight       = editing(func(t *textInput) { t.Move(1) })
	selectLeft      = editing(func(t *textInput) { t.MoveSelecting(-1, true) })
	selectRight     = editing(func(t *textInput) { t.MoveSelecting(1, true) })
	moveWordLeft    = editing((*textInput).MoveWordLeft)
	moveWordRight   = editing((*textInput).MoveWordRight)
	selectWordLeft  = editing(func(t *textInput) { t.MoveWordLeftSelecting(true) })
	selectWordRight = editing(func(t *textInput) { t.MoveWordRightSelecting(true) })
	moveToStart     = editing(func(t *textInput) { t.MoveToStart(false) })
	moveToEnd       = editing(func(t *textInput) { t.MoveToEnd(false) })
	selectToStart   = editing(func(t *textInput) { t.MoveToStart(true) })
	selectToEnd     = editing(func(t *textInput) { t.MoveToEnd(true) })
	deleteLeft      = editing((*textInput).Backspace)
	deleteRight     = editing((*textInput).Delete)
	deleteWordLeft  = editing((*textInput).DeleteWordLeft)
	deleteWordRight = editing((*textInput).DeleteWordRight)
	lineStart       = editing(func(t *textInput) { t.MoveToLineStart(false) })
	lineEnd         = editing(func(t *textInput) { t.MoveToLineEnd(false) })
	selectLineStart = editing(func(t *textInput) { t.MoveToLineStart(true) })
	selectLineEnd   = editing(func(t *textInput) { t.MoveToLineEnd(true) })
	deleteLineStart = editing((*textInput).DeleteToLineStart)
	deleteLineEnd   = editing((*textInput).DeleteToLineEnd)
	selectAll       = editing((*textInput).SelectAll)
	pasteClipboard  = textEdit(func(a *App) {
		a.editInput(func(t *textInput) { t.InsertText(a.GetClipboard()) })
	})
)

// textEditKeys are the editing keys every system's prompts have.
var textEditKeys = map[string]textEdit{
	"<Left>":      moveLeft,
	"<Right>":     moveRight,
	"<S-Left>":    selectLeft,
	"<S-Right>":   selectRight,
	"<C-Left>":    moveWordLeft,
	"<C-Right>":   moveWordRight,
	"<C-S-Left>":  selectWordLeft,
	"<C-S-Right>": selectWordRight,
	"<Home>":      lineStart,
	"<End>":       lineEnd,
	"<S-Home>":    selectLineStart,
	"<S-End>":     selectLineEnd,
	"<C-Home>":    moveToStart,
	"<C-End>":     moveToEnd,
	"<C-S-Home>":  selectToStart,
	"<C-S-End>":   selectToEnd,
	"<BS>":        deleteLeft,
	"<S-BS>":      deleteLeft,
	"<Del>":       deleteRight,
	"<C-BS>":      deleteWordLeft,
	"<C-w>":       deleteWordLeft,
	"<C-Del>":     deleteWordRight,
	"<C-v>":       pasteClipboard,
}

// platformTextEditKeys holds each system's own editing keys, by
// runtime.GOOS name.
var platformTextEditKeys = map[string]map[string]textEdit{
	"darwin":  macOSTextEditKeys,
	"windows": desktopTextEditKeys,
	"linux":   desktopTextEditKeys,
}

// desktopTextEditKeys are the keys Windows and Linux text fields add.
var desktopTextEditKeys = map[string]textEdit{
	"<C-a>": selectAll,
}

// macOSTextEditKeys are the keys Mac text fields edit with: Option moves
// and deletes by word, Cmd to the ends of the line, and Ctrl with a letter
// as in Emacs.
var macOSTextEditKeys = map[string]textEdit{
	"<A-Left>":    moveWordLeft,
	"<A-Right>":   moveWordRight,
	"<A-S-Left>":  selectWordLeft,
	"<A-S-Right>": selectWordRight,
	"<D-Left>":    lineStart,
	"<D-Right>":   lineEnd,
	"<D-S-Left>":  selectLineStart,
	"<D-S-Right>": selectLineEnd,
	"<D-Up>":      moveToStart,
	"<D-Down>":    moveToEnd,
	"<D-S-Up>":    selectToStart,
	"<D-S-Down>":  selectToEnd,
	"<A-BS>":      deleteWordLeft,
	"<A-Del>":     deleteWordRight,
	"<D-BS>":      deleteLineStart,
	"<D-a>":       selectAll,
	"<C-a>":       lineStart,
	"<C-e>":       lineEnd,
	"<C-b>":       moveLeft,
	"<C-f>":       moveRight,
	"<C-h>":       deleteLeft,
	"<C-d>":       deleteRight,
	"<C-k>":       deleteLineEnd,
}

// textEditFor returns the edit key makes in a prompt on goos.
func textEditFor(goos, key string) (textEdit, bool) {
	if edit, ok := platformTextEditKeys[goos][key]; ok {
		return edit, true
	}
	edit, ok := textEditKeys[key]
	return edit, ok
}

// moveByLine moves the cursor of text of more than one line, laid out as
// l, as the arrows, Home and End do there, reporting whether key is one.
func (a *App) moveByLine(l *textLayout, cursor int, key keys.Key) bool {
	if key.Mod&^keys.Shift != 0 || len(l.lines) == 0 {
		return false
	}
	to := 0
	switch key.Name {
	case "Up":
		to = l.moveLines(cursor, -1)
	case "Down":
		to = l.moveLines(cursor, 1)
	case "Home":
		to = l.lines[l.line(cursor)].start
	case "End":
		to = l.lines[l.line(cursor)].end
	default:
		return false
	}
	a.editInput(func(t *textInput) { t.SetCursor(to, key.Mod&keys.Shift != 0) })
	return true
}

// handleInputEditKey makes the edit a key press makes in the prompt, if
// it makes one.
func (a *App) handleInputEditKey(e *sdl.KeyboardEvent) bool {
	key, ok := keyToken(e)
	if !ok {
		return false
	}
	if a.promptOfLines() {
		a.promptLayout() // its lines, as the text is now
		if a.moveByLine(&a.promptText, a.input.Cursor, key) {
			return true
		}
	}
	edit, ok := textEditFor(runtime.GOOS, key.String())
	if ok {
		edit(a)
	}
	return ok
}
