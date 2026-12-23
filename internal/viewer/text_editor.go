package viewer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"onon/internal/watcher"
)

// The text being typed, in a prompt or a view's field, can be edited in an
// editor of the user's: it is written to a file, and comes back each time
// the editor saves it. Enter still finishes it, back in onon.

type textEditor struct {
	target uiEdit // whose view is nil for the prompt
	path   string // in a directory of its own
	text   string // as last written or read
	saved  bool   // the editor has changed it
	watch  *watcher.Document
	done   chan error // the editor's process ending
}

// editInEditor opens the text being typed in an editor.
func (a *App) editInEditor() {
	input := a.editingInput()
	if input == nil || a.editingSecret() || a.actionRepeated {
		return
	}
	a.closeTextEditor()
	target, ok := a.uiEditTarget()
	if !ok {
		target = uiEdit{input: input}
	}
	e, err := openTextEditor(a.config.Editor, input.Value, a.wakeLoop)
	if err != nil {
		a.message = "editor: " + err.Error()
		return
	}
	e.target = target
	a.textEditor = e
}

// openTextEditor opens text in the editor command says, calling wake once it
// is saved or the editor ends.
func openTextEditor(command, text string, wake func()) (*textEditor, error) {
	dir, err := os.MkdirTemp("", "onon-edit-")
	if err != nil {
		return nil, err
	}
	e := &textEditor{path: filepath.Join(dir, "text.txt"), text: text, done: make(chan error, 1)}
	if err := e.open(command, wake); err != nil {
		e.close()
		return nil, err
	}
	return e, nil
}

func (e *textEditor) open(command string, wake func()) error {
	err := os.WriteFile(e.path, []byte(e.text), 0o600)
	if err != nil {
		return err
	}
	if e.watch, err = watcher.NewDocument(e.path, 50*time.Millisecond); err != nil {
		return err
	}
	e.watch.SetOnChange(wake)
	e.watch.Record(e.path)
	cmd := editorCommand(command, e.path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		e.done <- cmd.Wait()
		wake()
	}()
	return nil
}

func (e *textEditor) close() {
	if e.watch != nil {
		e.watch.Close()
	}
	os.RemoveAll(filepath.Dir(e.path))
}

// read is the file's text, without the line end editors leave after the last
// line, and whether it is other than it was.
func (e *textEditor) read() (string, bool) {
	data, err := os.ReadFile(e.path)
	if err != nil {
		return "", false // between being removed and written again
	}
	text := strings.TrimPrefix(strings.ToValidUTF8(string(data), ""), "\ufeff")
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == strings.TrimRight(e.text, "\n") {
		return "", false
	}
	e.text = text
	return text, true
}

// closeTextEditor stops following the editor open, if one is.
func (a *App) closeTextEditor() {
	if a.textEditor != nil {
		a.textEditor.close()
		a.textEditor = nil
	}
}

// closePromptEditor is closeTextEditor for an editor of the prompt's text.
func (a *App) closePromptEditor() {
	if a.textEditor != nil && a.textEditor.target.view == nil {
		a.closeTextEditor()
	}
}

// pollTextEditor takes the text an editor saved.
func (a *App) pollTextEditor() {
	e := a.textEditor
	if e == nil {
		return
	}
	view := e.target.view
	if view != nil && (!view.visible || a.views.views[view.id] != view) {
		a.closeTextEditor()
		return
	}
	_, changed := e.watch.WaitForChange(0)
	ended := false
	select {
	case err := <-e.done:
		if err != nil {
			a.message = "editor: " + err.Error()
			a.pendingRedraw = true
			a.closeTextEditor()
			return
		}
		ended = true
	default:
	}
	if !changed && !ended {
		return
	}
	if text, ok := e.read(); ok {
		e.saved = true
		if view != nil {
			a.editUIText(e.target, func(t *textInput) { t.Set(text) })
		} else {
			a.editInput(func(t *textInput) { t.Set(text) })
		}
		a.pendingRedraw = true
	}
	// Quitting the editor comes back here, but a command that only opened
	// one ends before anything is saved.
	if ended && e.saved {
		a.raiseWindow()
	}
}

// editorCommand is the command that edits path: the editor option's, or
// without one the system's text editor.
func editorCommand(command, path string) *exec.Cmd {
	if args := commandArgs(command, path); len(args) > 0 {
		return exec.Command(args[0], args[1:]...)
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-t", path)
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	}
	return exec.Command("xdg-open", path)
}

// commandArgs splits a command into its arguments, at spaces outside quotes,
// with path in place of {file} or, without one, after the rest.
func commandArgs(command, path string) []string {
	var args []string
	var arg strings.Builder
	started, quote := false, rune(0)
	for _, r := range command + " " {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			started, quote = true, r
		case quote == 0 && r == ' ':
			if started {
				args = append(args, arg.String())
			}
			arg.Reset()
			started = false
		default:
			started = true
			arg.WriteRune(r)
		}
	}
	if len(args) == 0 {
		return nil
	}
	found := false
	for i := range args {
		found = found || strings.Contains(args[i], "{file}")
		args[i] = strings.ReplaceAll(args[i], "{file}", path)
	}
	if !found {
		args = append(args, path)
	}
	return args
}
