package viewer

import (
	"image/color"
	"math"
	"strconv"
	"strings"

	"onon/internal/config"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
)

// statusLayout is where the status bar goes: the status element, along
// the bottom of the window less its margin, holding a box for each side.
type statusLayout struct {
	bar         sdl.FRect // the status bar as a whole
	left, right string    // the text of each side, fitted to the space
	leftArea    sdl.FRect // behind the left text; empty when it has none
	rightArea   sdl.FRect // behind the right text; empty when it has none
	textX       int       // where the left text starts
	textEnd     int       // where the left text must end
	rightX      int       // where the right text starts
	baseline    int
}

// statusLayout lays out the status bar. While a frame is drawn it is laid
// out once, for the bar and the prompt's cursor and completion alike.
func (a *App) statusLayout() statusLayout {
	if a.frameStatusValid {
		return a.frameStatus
	}
	l := a.layoutStatus()
	if a.drawing {
		a.frameStatus, a.frameStatusValid = l, true
	}
	return l
}

func (a *App) layoutStatus() statusLayout {
	status, leftStyle, rightStyle := a.style(config.ElementStatus), a.style(config.ElementStatusLeft), a.style(config.ElementStatusRight)
	h := a.statusBarHeight()
	_, marginRight, marginBottom, marginLeft := a.insets(status.Margin.V)
	_, leftPadR, _, leftPadL := a.insets(leftStyle.Padding.V)
	_, rightPadR, _, rightPadL := a.insets(rightStyle.Padding.V)
	gap := a.ipx(status.Gap.V)
	strip := a.layoutEdges().status
	if strip.W == 0 {
		strip = sdl.FRect{W: float32(a.winW), H: float32(a.winH)} // hidden, laid out for its prompt
	}
	x0, x1 := int(math.Round(float64(strip.X+marginLeft))), int(math.Round(float64(strip.X+strip.W-marginRight)))
	y := int(math.Round(float64(strip.Y+strip.H-marginBottom))) - h
	l := statusLayout{bar: sdl.FRect{X: float32(x0), Y: float32(y), W: float32(x1 - x0), H: float32(h)}}
	input := a.promptInBar()
	pads := int(leftPadL + leftPadR + rightPadL + rightPadR)
	l.left, l.right = fitStatusText(a.fontFace, a.formatStatusBar(a.config.StatusBarLeft), a.formatStatusBar(a.config.StatusBarRight), x1-x0-pads, gap, input)
	rightW := 0
	if l.right != "" {
		rightW = measureText(a.fontFace, l.right) + int(rightPadL+rightPadR)
		l.rightArea = sdl.FRect{X: float32(x1 - rightW), Y: float32(y), W: float32(rightW), H: float32(h)}
		l.rightX = x1 - rightW + int(rightPadL)
	}
	leftW := 0
	switch {
	case input && rightW > 0:
		leftW = x1 - x0 - rightW - gap
	case input:
		leftW = x1 - x0
	case l.left != "":
		leftW = measureText(a.fontFace, l.left) + int(leftPadL+leftPadR)
	}
	if leftW > 0 {
		l.leftArea = sdl.FRect{X: float32(x0), Y: float32(y), W: float32(leftW), H: float32(h)}
	}
	l.textX, l.textEnd = x0+int(leftPadL), x0+leftW-int(leftPadR)
	l.baseline = y + a.statusBaselineOffset(h)
	return l
}

// statusReservedHeight is the height the status bar takes from the page
// view: none when it floats over the page.
func (a *App) statusReservedHeight() int {
	status := a.style(config.ElementStatus)
	if status.Floating.V {
		return 0
	}
	_, _, marginBottom, _ := a.insets(status.Margin.V)
	return a.statusBarHeight() + int(math.Round(float64(marginBottom)))
}

// statusTop is the top of the status bar, which completion opens above.
func (a *App) statusTop() int {
	return int(a.statusLayout().bar.Y)
}

func (a *App) statusBaselineOffset(h int) int {
	m := a.fontFace.Metrics()
	return (h + m.Ascent.Ceil() - m.Descent.Ceil()) / 2
}

func (a *App) drawStatusBar(renderer *sdl.Renderer) error {
	l := a.statusLayout()
	status, leftStyle, rightStyle := a.style(config.ElementStatus), a.style(config.ElementStatusLeft), a.style(config.ElementStatusRight)
	a.drawBox(renderer, status, l.bar)
	// The sides grow and shrink with their text, the left from the bar's
	// left edge and the right from its right.
	// With a stretch, a side thins as it grows fast and swells as a spring
	// pulls it back, about its middle, as a bubble does.
	tr := a.anim(config.MotionPrompt, config.MomentChange)
	leftW, leftStretch := a.glideLength(tweenKey{kind: "status left"}, float64(l.leftArea.W), tr)
	rightW, rightStretch := a.glideLength(tweenKey{kind: "status right"}, float64(l.rightArea.W), tr)
	side := func(x, w, stretch float64) sdl.FRect {
		y0, y1 := squeeze(float64(l.bar.Y), float64(l.bar.Y+l.bar.H), stretch)
		return sdl.FRect{X: float32(x), Y: float32(y0), W: float32(w), H: float32(y1 - y0)}
	}
	leftW = max(0, leftW)
	rightW = max(0, rightW)
	leftBox := side(float64(l.bar.X), leftW, leftStretch)
	rightBox := side(float64(l.bar.X+l.bar.W)-rightW, rightW, rightStretch)
	a.drawBox(renderer, leftStyle, leftBox)
	a.drawBox(renderer, rightStyle, rightBox)
	// The left text scrolls with a long prompt, so it is clipped to its
	// side, and to the side's box while that grows; the cursor's width
	// past the end is kept visible. Text fading out keeps its room.
	_, padRight, _, _ := a.insets(leftStyle.Padding.V)
	end := float32(l.textEnd)
	if l.left == "" && a.motion.fadingText != "" {
		end = l.bar.X + l.bar.W - padRight
	}
	if boxDrawn(leftStyle) {
		end = min(end, leftBox.X+leftBox.W-padRight)
	}
	textW := end - float32(l.textX)
	if textW > 0 {
		textW += a.hairline()
	} else if a.promptInBar() && textW >= 0 {
		textW = a.hairline()
	} else {
		textW = 0
	}
	textBox := sdl.FRect{X: float32(l.textX), Y: l.bar.Y, W: textW, H: l.bar.H}
	err := a.withClip(renderer, textBox, func() error {
		if !a.promptInBar() {
			return a.drawStatusMessage(renderer, l, leftStyle)
		}
		a.motion.fadingText = ""
		return a.drawPromptText(renderer, a.promptLayout(), leftStyle)
	})
	if err != nil {
		return err
	}
	// The right text keeps its place in its side as the side glides, so
	// it moves with it, as a tab's label does, rather than jumping to
	// where the side will be.
	rightX := l.rightX + int(math.Round(float64(rightBox.X-l.rightArea.X)))
	drawRight := func() error {
		return a.drawText(renderer, l.right, rightX, l.baseline, a.textColor(rightStyle, false))
	}
	if boxDrawn(rightStyle) {
		return a.withClip(renderer, rightBox, drawRight)
	}
	return drawRight()
}

// boxDrawn reports whether st draws anything for its box, so that what
// is inside the box should stay inside it.
func boxDrawn(st *config.Style) bool {
	return st.Fill.V.Alpha > 0 || st.BorderWidth.V > 0 || st.Shadow.V.N > 0 || st.Shader.V != "" || st.Draw.V != nil
}

// drawPromptText draws the open prompt's line: its text, selection and
// cursor, its prefix, such as : or /, in the accent colour. In the status
// bar the line is the left template, the prompt in place of {message}.
func (a *App) drawPromptText(renderer *sdl.Renderer, p promptLayout, st *config.Style) error {
	// The text is laid out once for its selection, its composition and
	// its cursor.
	layout := a.promptTextLayout(p)
	a.drawTextSelection(renderer, &layout, &a.input)
	fg := a.textColor(st, false)
	x := a.promptOrigin() - p.start
	display, _ := a.inputDisplay()
	shown, composeStart, composeLen := a.compose(&a.input, display)
	before, after := "", ""
	if p.inBar {
		var found bool
		before, after, found = strings.Cut(a.config.StatusBarLeft, "{message}")
		if !found {
			if err := a.drawText(renderer, a.statusLayout().left, x, p.baseline, fg); err != nil {
				return err
			}
			a.drawTextCursor(renderer, &layout, &a.input, tweenKey{kind: "cursor", text: display})
			return nil
		}
	}
	prompt := a.style(config.ElementPrompt)
	parts := []struct {
		text string
		clr  color.RGBA
	}{
		{a.formatStatusBar(before), fg},
		{a.inputPrefix(), a.textColor(prompt, false)},
		{shown, fg},
		{a.formatStatusBar(after), fg},
	}
	for _, part := range parts {
		if part.text == "" {
			continue
		}
		if err := a.drawText(renderer, part.text, x, p.baseline, part.clr); err != nil {
			return err
		}
		x += measureText(a.fontFace, part.text)
	}
	a.drawComposition(renderer, &layout, composeStart, composeLen, st.Text.V)
	a.drawTextCursor(renderer, &layout, &a.input, tweenKey{kind: "cursor", text: display})
	return nil
}

// promptTextLayout is the prompt's text as drawn, after its prefix,
// scrolled with it.
func (a *App) promptTextLayout(p promptLayout) textLayout {
	display, _ := a.inputDisplay()
	display, _, _ = a.compose(&a.input, display)
	top, bottom := a.statusTextSpan(p.baseline)
	return textLayout{
		face:       a.fontFace,
		lines:      layoutLines(a.fontFace, display, 0, false),
		x:          float32(a.promptOrigin() + measureText(a.fontFace, a.inputPrefix())),
		y:          float32(top),
		lineHeight: bottom - top,
	}
}

// drawStatusMessage draws the left text outside a prompt: a new message
// comes in, and the last text goes once there is none.
func (a *App) drawStatusMessage(renderer *sdl.Renderer, l statusLayout, st *config.Style) error {
	m := &a.motion
	text, entering := l.left, true
	var key tweenKey
	switch {
	case text != "":
		m.fadingText = text
		key = tweenKey{kind: "message in", text: a.message}
	case m.fadingText != "":
		text, entering = m.fadingText, false
		key = tweenKey{kind: "message out", text: m.fadingText}
	default:
		return nil
	}
	moment := config.MomentEnter
	if !entering {
		moment = config.MomentExit
	}
	h := float32(a.fontFace.Metrics().Height.Ceil())
	rect := sdl.FRect{X: float32(l.textX), Y: float32(l.baseline) - h*0.75, W: float32(measureText(a.fontFace, text)), H: h}
	ly, done := a.layerAt(a.anim(config.MotionMessage, moment), a.played(key), entering, layerCtx{rect: rect, side: "bottom", auto: float64(l.bar.H)})
	if !entering && done {
		m.fadingText = ""
		return nil
	}
	return a.drawLayer(ly, rect, func() error { return a.drawText(renderer, text, l.textX, l.baseline, a.textColor(st, false)) })
}

// promptStart is how far into the left status text the prompt begins: the
// width of whatever the template shows before {message}.
func (a *App) promptStart() int {
	before, _, found := strings.Cut(a.config.StatusBarLeft, "{message}")
	if !found {
		return 0
	}
	return measureText(a.fontFace, a.formatStatusBar(before))
}

// inputDisplay returns the input as shown and the part of it before the
// cursor.
func (a *App) inputDisplay() (display, left string) {
	return a.shownInput(a.input.Value), a.shownInput(a.input.Left())
}

// shownInput is typed as shown on one line, a rune for each of its own:
// masked if it is a secret, and with a sign for each line's end.
func (a *App) shownInput(typed string) string {
	if a.inputMasked() {
		return maskText(typed)
	}
	return strings.ReplaceAll(typed, "\n", "↵")
}

// promptOrigin is the x at which the prompt starts. Long input scrolls left,
// keeping its start hidden, so the cursor stays on screen.
func (a *App) promptOrigin() int {
	l := a.promptLayout()
	start := l.textX + l.start
	display, left := a.inputDisplay()
	prefixWidth := measureText(a.fontFace, a.inputPrefix())
	cursor := start + prefixWidth + measureText(a.fontFace, left)
	limit := l.textEnd - measureText(a.fontFace, "  ") // leave room past the cursor
	end := start + prefixWidth + measureText(a.fontFace, display)
	switch {
	case cursor-a.inputScroll > limit:
		a.inputScroll = cursor - limit
	case cursor-a.inputScroll < start+prefixWidth: // keep a prefix's width of context
		a.inputScroll = cursor - start - prefixWidth
	}
	a.inputScroll = clampInt(a.inputScroll, 0, max(0, end-limit))
	return start - a.inputScroll
}

// statusTextSpan is the top and bottom of the glyphs of a line of UI
// text on baseline.
func (a *App) statusTextSpan(baseline int) (int, int) {
	m := a.fontFace.Metrics()
	return baseline - m.Ascent.Ceil(), baseline + m.Descent.Ceil()
}

// fitStatusText keeps the two sides of the status bar from overlapping in
// width. Each side is truncated towards a fair share of the space; while an
// input prompt is on the left it stays whole, and the right side is hidden
// if the two would collide.
func fitStatusText(face font.Face, left, right string, width, gap int, keepLeft bool) (string, string) {
	lw, rw := measureText(face, left), measureText(face, right)
	if right == "" || lw+gap+rw <= width {
		return left, right
	}
	if keepLeft {
		return left, ""
	}
	right = truncateText(face, right, max(width/2, width-gap-lw))
	left = truncateText(face, left, width-gap-measureText(face, right))
	if measureText(face, left)+gap+measureText(face, right) > width {
		return truncateText(face, left, width), "" // too narrow for both
	}
	return left, right
}

// statusBarHeight is the height of the status bar: a line of text and the
// left side's padding above and below it.
func (a *App) statusBarHeight() int {
	top, _, bottom, _ := a.insets(a.style(config.ElementStatusLeft).Padding.V)
	return a.uiLineHeight() + int(math.Round(float64(top+bottom)))
}

// uiLineHeight is the height of a line of UI text.
func (a *App) uiLineHeight() int {
	if a.fontFace == nil {
		return 0
	}
	metrics := a.fontFace.Metrics()
	return max(metrics.Height.Ceil(), metrics.Ascent.Ceil()+metrics.Descent.Ceil())
}

// formatStatusBar is template with its tokens replaced. The status bar is
// formatted several times a frame, mostly to what it was last time, so the
// text is worked out in memory kept for it, and a string only made of it
// when it has changed.
func (a *App) formatStatusBar(template string) string {
	if !strings.ContainsAny(template, "{$") {
		return template
	}
	b := a.statusText.buffer[:0]
	for i := 0; i < len(template); {
		switch c := template[i]; {
		case c == '$' && strings.HasPrefix(template[i:], "$$"):
			b = append(b, '$')
			i += 2
			continue
		case c == '{':
			if end := strings.IndexByte(template[i:], '}'); end > 0 {
				// Its value is worked out only if it is there.
				if with, ok := a.appendStatusToken(b, template[i+1:i+end]); ok {
					b = with
					i += end + 1
					continue
				}
			}
		}
		b = append(b, template[i])
		i++
	}
	return a.statusText.text(template, b)
}

// statusText keeps what each of the status bar's templates was last
// formatted to.
type statusText struct {
	buffer []byte
	last   map[string]string
}

// text is b, the text of template, as a string.
func (s *statusText) text(template string, b []byte) string {
	s.buffer = b
	last, ok := s.last[template]
	if ok && last == string(b) {
		return last
	}
	if s.last == nil || !ok && len(s.last) >= 16 {
		s.last = map[string]string{} // those of a config since changed go
	}
	last = string(b)
	s.last[template] = last
	return last
}

// appendStatusToken appends the value of the status bar token {name} to b,
// and returns false for a name that is none.
func (a *App) appendStatusToken(b []byte, name string) ([]byte, bool) {
	switch name {
	case "message":
		return a.appendStatusMessage(b), true
	case "input":
		switch {
		case a.mode == modeNormal:
		case a.inputMasked():
			b = appendMasked(append(b, a.inputPrefix()...), a.input.Value)
		default:
			b = append(b, a.input.Value...)
		}
	case "prompt":
		if a.mode == modeSearch {
			b = append(b, a.searchPromptToken()...)
		}
	case "page":
		first, last := a.statusPages()
		b = strconv.AppendInt(b, int64(first+1), 10)
		if last != first {
			b = strconv.AppendInt(append(b, '-'), int64(last+1), 10)
		}
	case "label":
		first, last := a.statusPages()
		b = a.appendPageLabel(b, first)
		if last != first {
			b = a.appendPageLabel(append(b, '-'), last)
		}
	case "total":
		b = strconv.AppendInt(b, int64(a.pageCount), 10)
	case "mode":
		b = append(b, a.renderMode.String()...)
	case "fit":
		b = append(b, a.fitMode.String()...)
	case "rot":
		b = strconv.AppendFloat(b, a.rotation, 'f', 0, 64)
	case "zoom":
		b = append(strconv.AppendFloat(b, a.zoom*100, 'f', 0, 64), '%')
	case "dual":
		b = append(b, boolWord(a.dualPage, "dual", "single")...)
	case "cover":
		b = append(b, boolWord(a.firstPageOffset, "cover", "flat")...)
	case "search":
		if a.search.query != "" && len(a.search.order) > 0 && a.search.current >= 0 {
			b = strconv.AppendInt(append(b, '['), int64(a.search.current+1), 10)
			b = strconv.AppendInt(append(b, '/'), int64(len(a.search.order)), 10)
			b = append(b, ']')
		}
	case "document":
		if a.docName != "" {
			b = append(b, a.tabDisplayName(a.tab)...)
		}
	case "modified":
		b = append(b, boolWord(a.unsaved, "[+] ", "")...)
	default:
		return b, false
	}
	return b, true
}

// appendStatusMessage appends the status bar's message to b, or the open
// prompt's text in place of it while the prompt is in the bar.
func (a *App) appendStatusMessage(b []byte) []byte {
	if !a.promptInBar() {
		return append(b, a.message...)
	}
	b = append(b, a.inputPrefix()...)
	if a.inputMasked() {
		return appendMasked(b, a.input.Value)
	}
	return append(b, a.shownInput(a.input.Value)...)
}

// statusPages are the first and last pages of the spread shown, or the
// page shown, twice.
func (a *App) statusPages() (first, last int) {
	if a.dualPage && len(a.rows) > 0 && a.page >= 0 && a.page < len(a.pageToRow) {
		if pages := a.rows[a.pageToRow[a.page]].pages; len(pages) >= 2 {
			return pages[0], pages[len(pages)-1]
		}
	}
	return a.page, a.page
}

func (a *App) pageLabel(page int) string { return string(a.appendPageLabel(nil, page)) }

func (a *App) appendPageLabel(b []byte, page int) []byte {
	if page >= 0 && page < len(a.pageMetrics) && a.pageMetrics[page].label != "" {
		return append(b, a.pageMetrics[page].label...)
	}
	return strconv.AppendInt(b, int64(page+1), 10)
}

func (a *App) inputPrefix() string {
	switch a.mode {
	case modeCommand:
		return ":"
	case modeGotoPage:
		return " GOTO "
	case modeSearch:
		return a.searchPromptToken()
	case modePassword:
		return " Password: "
	case modePrompt:
		return " " + a.promptState.label + ": "
	default:
		return ""
	}
}

func (a *App) searchPromptToken() string {
	if a.searchInput == searchModeBackward {
		return "?"
	}
	return "/"
}
