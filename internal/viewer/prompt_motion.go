package viewer

import (
	"onon/internal/config"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// A prompt's box comes in and goes as views do, by motion.panel. One leaving
// is drawn as it was when it closed.

// promptSnapshot is what the prompt's box is drawn from.
type promptSnapshot struct {
	mode        mode
	state       promptState
	popped      bool
	search      searchMode
	input       textInput
	inputScroll int
	text        textLayout
	scroll      [2]int
	composition string // none
	frame       uint64 // the last drawn when it closed
}

// swapPrompt puts s in place of the prompt, and the prompt in s.
func (a *App) swapPrompt(s *promptSnapshot) {
	a.mode, s.mode = s.mode, a.mode
	a.promptState, s.state = s.state, a.promptState
	a.promptPopped, s.popped = s.popped, a.promptPopped
	a.searchInput, s.search = s.search, a.searchInput
	a.input, s.input = s.input, a.input
	a.inputScroll, s.inputScroll = s.inputScroll, a.inputScroll
	a.promptText, s.text = s.text, a.promptText
	a.promptScroll, s.scroll = s.scroll, a.promptScroll
	a.composition, s.composition = s.composition, a.composition
}

// startClosingPrompt draws the prompt's box leaving from now, before it
// closes.
func (a *App) startClosingPrompt() {
	m := &a.motion
	if m.promptFrame == 0 || m.promptFrame+1 < m.frame || !a.anim(config.MotionPanel, config.MomentExit).Moves() {
		return // never seen, or gone at once
	}
	delete(m.plays, tweenKey{kind: "prompt out"})
	m.closingPrompt = &promptSnapshot{
		mode: a.mode, state: a.promptState, popped: a.promptPopped, search: a.searchInput,
		input: a.input, inputScroll: a.inputScroll, text: a.promptText, scroll: a.promptScroll,
		frame: m.promptFrame,
	}
	a.promptText = textLayout{} // which it keeps
}

// drawFloatingPrompt draws the open prompt's box, if it has one, coming in as
// it opens, over the one before it going. One opened as another closes, as
// when one question follows another, takes its place where it is.
func (a *App) drawFloatingPrompt(renderer *sdl.Renderer) error {
	m := &a.motion
	_, floating := a.floatingPrompt()
	if s := m.closingPrompt; s != nil {
		if floating && s.frame+1 == m.frame {
			m.closingPrompt = nil
		} else if err := a.drawClosingPrompt(renderer, s); err != nil {
			return err
		}
	}
	if !floating {
		return nil
	}
	m.promptFrame = m.frame
	_, err := a.drawPromptMoving(renderer, "prompt in", true)
	return err
}

func (a *App) drawClosingPrompt(renderer *sdl.Renderer, s *promptSnapshot) error {
	a.swapPrompt(s)
	defer a.swapPrompt(s)
	done := true
	var err error
	if _, floating := a.floatingPrompt(); floating { // still, if the option changed
		done, err = a.drawPromptMoving(renderer, "prompt out", false)
	}
	if done {
		a.motion.closingPrompt = nil
	}
	return err
}

// drawPromptMoving draws the prompt's box as far into entering or leaving as
// key has played, and reports whether that is over.
func (a *App) drawPromptMoving(renderer *sdl.Renderer, key string, entering bool) (bool, error) {
	p := a.promptLayout()
	p.leaving = !entering
	placement, _ := a.floatingPrompt()
	moment := config.MomentEnter
	if !entering {
		moment = config.MomentExit
	}
	side := anchorSide(placement.Anchor)
	ctx := layerCtx{rect: p.box, side: side, auto: a.edgeDistance(p.box, side)}
	l, done := a.layerAt(a.anim(config.MotionPanel, moment), a.played(tweenKey{kind: key}), entering, ctx)
	if done && !entering {
		return true, nil
	}
	if l == restLayer {
		return done, a.drawPromptBox(renderer, p)
	}
	return done, a.drawScaledPanel(renderer, l, p.box, func() error { return a.drawPromptBox(renderer, p) })
}
