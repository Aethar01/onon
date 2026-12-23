package viewer

import (
	"strings"

	"onon/internal/config"
)

// A prompt asks one question in the status bar and passes the answer, taken
// exactly as typed, to a callback when Enter is pressed. One that takes lines
// leaves the bar for a box of its own once it has more than one.

type promptState struct {
	name   string // the prompts option's for it, if not prompt
	label  string
	prefix string // the label as the prompt shows it
	answer func(string)
	lines  bool   // the answer may be of more than one line
	masked bool   // the answer is a secret, shown as stars
	cancel func() // called if the prompt is closed without an answer
	// generation is of the Lua that asked, or 0 for onon's own.
	generation int
}

func (a *App) askPrompt(label, initial string, answer func(string)) {
	a.closeAllUI()
	a.ask(promptState{label: label, answer: answer}, initial)
}

// AskPrompt asks what Lua does, over any menu it was asked from.
func (a *App) AskPrompt(prompt config.Prompt) error {
	answer := func(text string, ok bool) {
		a.afterLuaViewCallback("prompt", prompt.Answer(text, ok))
	}
	a.ask(promptState{
		label: prompt.Label, lines: prompt.Lines, masked: prompt.Secret, generation: prompt.Generation,
		answer: func(text string) { answer(text, true) },
		cancel: func() { answer("", false) },
	}, prompt.Text)
	return nil
}

// ask asks p in place of any prompt open, leaving a list it was asked from
// open.
func (a *App) ask(p promptState, initial string) {
	a.closePrompt()
	a.closePromptEditor()
	p.prefix = " " + p.label + ": "
	a.promptState = p
	a.input.Set(initial)
	a.promptScroll = [2]int{}
	a.setPrompt(modePrompt, p.lines && strings.Contains(initial, "\n"))
}

// promptTakesLines reports whether the open prompt's answer may be of more
// than one line.
func (a *App) promptTakesLines() bool {
	return a.mode == modePrompt && a.promptState.lines && !a.promptState.masked
}

// takesLines reports whether the text target is of, or the prompt's with no
// view, may be of more than one line.
func (a *App) takesLines(target uiEdit) bool {
	if target.view == nil {
		return a.promptTakesLines()
	}
	f := target.view.fields[target.id]
	return f != nil && f.lines > 1
}

// newLine starts a new line in the text typed, where it takes them.
func (a *App) newLine() {
	if target, _ := a.uiEditTarget(); a.takesLines(target) {
		a.editInput(func(t *textInput) { t.InsertText("\n") })
	}
}

// expandPrompt takes a prompt of lines out of the status bar into a box, or
// one of a single line back.
func (a *App) expandPrompt() {
	if a.promptTakesLines() && !strings.Contains(a.input.Value, "\n") {
		a.setPrompt(a.mode, !a.promptPopped)
	}
}

// closePrompt closes the prompt open, if one is, without an answer. What asked
// is told once it has closed, and may ask again.
func (a *App) closePrompt() {
	if cancel := a.dropPrompt(); cancel != nil {
		cancel()
	}
}

// dropPrompt is closePrompt, but returns what tells whatever asked.
func (a *App) dropPrompt() (cancel func()) {
	switch a.mode {
	case modeNormal:
		return nil
	case modePassword:
		a.passwordPrompt = pendingPasswordPrompt{}
	case modePrompt:
		cancel = a.promptState.cancel
	}
	a.closeCompletion()
	a.setMode(modeNormal) // while it is known where the prompt sat
	a.promptState = promptState{}
	a.input.Reset()
	a.ignoreText = ""
	return cancel
}

// inputMasked reports whether what is typed is a secret.
func (a *App) inputMasked() bool {
	return a.mode == modePassword || a.mode == modePrompt && a.promptState.masked
}

func (a *App) answerPrompt(value string) {
	answer := a.promptState.answer
	a.promptState = promptState{}
	if answer != nil {
		answer(value)
	}
}
