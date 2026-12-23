package viewer

import "strings"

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
}

func (a *App) askPrompt(label, initial string, answer func(string)) {
	a.closeAllUI()
	a.ask(promptState{label: label, answer: answer}, initial)
}

// ask asks p, leaving a list it was asked from open.
func (a *App) ask(p promptState, initial string) {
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

// cancelPrompt forgets the prompt without an answer.
func (a *App) cancelPrompt() {
	a.setMode(modeNormal) // while it is known where the prompt sat
	cancel := a.promptState.cancel
	a.promptState = promptState{}
	if cancel != nil {
		cancel()
	}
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
