package viewer

import (
	"math"

	"onon/internal/config"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// promptLayout is where the open prompt's line of text goes: in the
// status bar, on its left, or in a box of its own where the prompts
// option places it.
type promptLayout struct {
	inBar    bool
	box      sdl.FRect // behind the prompt
	textX    int       // where its line starts
	textEnd  int       // where its line must end
	start    int       // how far into the line the prompt begins
	baseline int
	lines    int  // how many lines of a prompt of lines show, and 0 for others
	leaving  bool // closed, and drawn without its cursor as it goes
}

// promptName is the name the prompts option gives the open prompt, and
// "" outside one.
func (a *App) promptName() string {
	switch a.mode {
	case modeCommand:
		return "command"
	case modeGotoPage:
		return "go_to"
	case modePassword:
		return "password"
	case modePrompt:
		if a.promptState.name != "" {
			return a.promptState.name
		}
		return "prompt"
	case modeSearch:
		return "search"
	}
	return ""
}

// floatingPrompt is where the open prompt's box sits, and false when no
// prompt is open or it is in the status bar. A prompt that asks for what the
// option has no place for sits where other prompts do.
func (a *App) floatingPrompt() (config.PromptPlacement, bool) {
	p, ok := a.config.Prompts[a.promptName()]
	if !ok && a.mode == modePrompt {
		p = a.config.Prompts["prompt"]
	}
	if p.Anchor == "" && a.promptPopped {
		p.Anchor = "center"
	}
	return p, p.Anchor != ""
}

// promptOfLines reports whether the open prompt shows more than one line,
// as one that takes them does in a box.
func (a *App) promptOfLines() bool {
	return a.promptTakesLines() && !a.promptInBar()
}

// promptInBar reports whether a prompt is open in the status bar, taking
// the place of its left text.
func (a *App) promptInBar() bool {
	_, floating := a.floatingPrompt()
	return a.mode != modeNormal && !floating
}

// setMode opens, closes or switches the prompt. A prompt in the status bar
// shows the bar while it is open, so when that shows or hides the bar the
// change is a relayout like the bar toggled: it slides as motion.edges
// says, and the page keeps its place.
func (a *App) setMode(m mode) {
	if m != a.mode {
		a.closePromptEditor()
		a.setPrompt(m, false)
	}
}

// setPrompt is setMode for a prompt popped out of the status bar, or not.
func (a *App) setPrompt(m mode, popped bool) {
	old, wasPopped := a.mode, a.promptPopped
	if _, floating := a.floatingPrompt(); floating && (m != old || !popped) {
		a.startClosingPrompt()
	}
	before := a.statusVisible()
	a.mode, a.promptPopped = m, popped
	if a.statusVisible() == before {
		return
	}
	a.mode, a.promptPopped = old, wasPopped
	a.relayoutWithViewportAnchor(func() { a.mode, a.promptPopped = m, popped })
}

func (a *App) promptLayout() promptLayout {
	p, floating := a.floatingPrompt()
	if !floating {
		l := a.statusLayout()
		return promptLayout{inBar: true, box: l.leftArea, textX: l.textX, textEnd: l.textEnd, start: a.promptStart(), baseline: l.baseline}
	}
	st := a.style(config.ElementPromptBox)
	top, right, bottom, left := a.insets(st.Padding.V)
	line := a.uiLineHeight()
	area := a.documentRect()
	gap := 0
	if p.Anchor != "center" {
		gap = a.ipx(12)
	}
	width := p.Width
	if width.Value == 0 {
		width = config.UISize{Value: 50, Percent: true}
	}
	areaW := max(1, int(area.W)-2*gap)
	least := 1
	if width.Percent {
		least = min(a.ipx(320), areaW) // a share of a small window still holds a command
	}
	w := clampInt(int(math.Round(a.uiLength(width, float64(a.winW)))), least, areaW)
	inside, lines := line, 0
	if a.promptOfLines() {
		width := w - int(math.Round(float64(left))) - int(math.Round(float64(right))) - measureText(a.fontFace, a.promptState.prefix)
		display, _, _ := a.compose(&a.input, a.input.Value)
		x, y := a.promptText.x, a.promptText.y
		a.promptText = a.promptText.relaid(a.fontFace, display, max(1, width), true)
		a.promptText.x, a.promptText.y = x, y // where it was last drawn
		// It grows with the text to half the page's height, then scrolls.
		height := a.promptText.lineHeight
		lines = min(max(len(a.promptText.lines), 3), max(2, int(area.H)/2/height))
		inside = lines*height + 2*a.promptLinesInset()
	}
	h := inside + int(math.Round(float64(top+bottom)))
	x, y := anchorIn(area, p.Anchor, w, h, gap)
	return promptLayout{
		box:      sdl.FRect{X: float32(x), Y: float32(y), W: float32(w), H: float32(h)},
		textX:    x + int(math.Round(float64(left))),
		textEnd:  x + w - int(math.Round(float64(right))),
		baseline: y + int(math.Round(float64(top))) + a.statusBaselineOffset(line),
		lines:    lines,
	}
}

// drawPromptBox draws a prompt the prompts option places in a box of its
// own.
func (a *App) drawPromptBox(renderer *sdl.Renderer, p promptLayout) error {
	st := a.style(config.ElementPromptBox)
	a.drawBox(renderer, st, p.box)
	if p.lines > 0 {
		return a.drawPromptLines(renderer, p, st)
	}
	// Long input scrolls in the box, its cursor kept in sight.
	clip := sdl.FRect{X: float32(p.textX), Y: p.box.Y, W: float32(p.textEnd-p.textX) + a.hairline(), H: p.box.H}
	return a.withClip(renderer, clip, func() error { return a.drawPromptText(renderer, p, st) })
}

// promptLinesInset is the room above and below a prompt's lines, which is
// what one line has in the height of a box of one.
func (a *App) promptLinesInset() int {
	return max(0, (a.uiLineHeight()-faceLineHeight(a.fontFace))/2)
}

// drawPromptLines draws a prompt of lines in its box: what it asks for, and
// its text beside that.
func (a *App) drawPromptLines(renderer *sdl.Renderer, p promptLayout, st *config.Style) error {
	ascent := a.fontFace.Metrics().Ascent.Ceil()
	top, _, _, _ := a.insets(st.Padding.V)
	y := int(math.Round(float64(p.box.Y+top))) + a.promptLinesInset()
	if err := a.drawText(renderer, a.promptState.prefix, p.textX, y+ascent, a.textColor(a.style(config.ElementPrompt), false)); err != nil {
		return err
	}
	a.promptText = a.drawEditBox(renderer, editBox{
		input: &a.input, display: a.input.Value, face: a.fontFace,
		x: p.textEnd - a.promptText.width, y: y, width: a.promptText.width, lines: p.lines,
		scroll: &a.promptScroll, last: &a.promptText, focused: !p.leaving,
		textColor: a.textColor(st, false), phColor: a.textColor(st, true), compositionColor: st.Text.V,
		cursor: tweenKey{kind: "cursor", text: a.input.Value},
	})
	return nil
}
