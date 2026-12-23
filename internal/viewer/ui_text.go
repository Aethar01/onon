package viewer

import (
	"math"
	"strings"
	"unicode/utf8"

	"onon/internal/config"
	"onon/internal/textinput"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// Text being edited, in the status bar's prompt, a view's prompt or a
// text field, is laid out, drawn with its selection and cursor, composed
// with an input method, and found under the pointer the same way.

// appendMasked appends s to b as maskText masks it.
func appendMasked(b []byte, s string) []byte {
	for range utf8.RuneCountInString(s) {
		b = append(b, "•"...)
	}
	return b
}

// maskText is text hidden as a password is.
func maskText(s string) string {
	return strings.Repeat("•", utf8.RuneCountInString(s))
}

// textLine is a line of text as laid out, holding runes start to end of
// the whole.
type textLine struct {
	text       string
	start, end int
}

// textLayout is text being edited as drawn: its face and lines, where the
// first line's text starts, scrolled, and how far apart lines are.
type textLayout struct {
	face       font.Face
	lines      []textLine
	x, y       float32
	lineHeight int
	of         string // the text laid out, and what for, to lay it out once
	width      int
	multiline  bool
}

// relaid is s laid out as layoutLines does, or l where that is the same,
// whose memory it has.
func (l textLayout) relaid(face font.Face, s string, width int, multiline bool) textLayout {
	if len(l.lines) > 0 && l.face == face && l.of == s && l.width == width && l.multiline == multiline {
		return l
	}
	return textLayout{
		face: face, lines: layoutLines(l.lines, face, s, width, multiline), lineHeight: faceLineHeight(face),
		of: s, width: width, multiline: multiline,
	}
}

// layoutLines lays s out: on one line, or broken at newlines and between
// words to at most width pixels in face. It has the memory of lines, those
// there were before.
func layoutLines(lines []textLine, face font.Face, s string, width int, multiline bool) []textLine {
	lines = lines[:0]
	if !multiline {
		return append(lines, textLine{text: s, end: utf8.RuneCountInString(s)})
	}
	offset := 0
	for para := range strings.SplitSeq(s, "\n") {
		runes := []rune(para)
		for _, seg := range wrapSegments(face, runes, width) {
			lines = append(lines, textLine{text: string(runes[seg[0]:seg[1]]), start: offset + seg[0], end: offset + seg[1]})
		}
		offset += len(runes) + 1 // past the newline
	}
	return lines
}

// advanceRunes adds the horizontal advance of runes (with kerning from prev)
// onto adv, matching font.Drawer.MeasureString.
func advanceRunes(face font.Face, adv fixed.Int26_6, prev rune, runes []rune) (fixed.Int26_6, rune) {
	for _, r := range runes {
		if prev >= 0 {
			adv += face.Kern(prev, r)
		}
		a, ok := face.GlyphAdvance(r)
		if !ok {
			continue
		}
		adv += a
		prev = r
	}
	return adv, prev
}

// wrapSegments breaks runes into lines at most width pixels wide, after
// the spaces following a word, a word too long for a line broken where it
// reaches the edge. Every rune is in a segment, so they run on unbroken.
func wrapSegments(face font.Face, runes []rune, width int) [][2]int {
	var segs [][2]int
	start, fits := 0, 0 // the line's start, and the end of what fits on it
	var lineAdv fixed.Int26_6
	prev := rune(-1)
	for i := 0; i < len(runes); {
		j := i
		for j < len(runes) && runes[j] != ' ' {
			j++
		}
		k := j
		for k < len(runes) && runes[k] == ' ' {
			k++
		}
		wordAdv, wordPrev := advanceRunes(face, lineAdv, prev, runes[i:j])
		switch {
		case wordAdv.Ceil() <= width:
			lineAdv, prev = advanceRunes(face, wordAdv, wordPrev, runes[j:k])
			fits, i = k, k
		case fits > start:
			segs = append(segs, [2]int{start, fits})
			start = fits
			lineAdv, prev = 0, -1
		default: // a word too long for a line of its own
			cut := start + max(1, len(fittingRunes(face, runes[start:j], width)))
			segs = append(segs, [2]int{start, cut})
			start, fits, i = cut, cut, cut
			lineAdv, prev = 0, -1
		}
	}
	return append(segs, [2]int{start, len(runes)})
}

// fittingRunes is the longest prefix of runes that fits in width pixels.
func fittingRunes(face font.Face, runes []rune, width int) []rune {
	var adv fixed.Int26_6
	prev := rune(-1)
	n := 0
	for n < len(runes) {
		r := runes[n]
		nextAdv := adv
		if prev >= 0 {
			nextAdv += face.Kern(prev, r)
		}
		if a, ok := face.GlyphAdvance(r); ok {
			nextAdv += a
			prev = r
		}
		if nextAdv.Ceil() > width {
			break
		}
		adv = nextAdv
		n++
	}
	return runes[:n]
}

// line is the index of the line the rune index falls in: at a break, the
// line it starts.
func (l *textLayout) line(index int) int {
	line := 0
	for i, ln := range l.lines {
		if ln.start <= index {
			line = i
		}
	}
	return line
}

// wraps reports whether line i goes on in the next, rather than ending.
func (l *textLayout) wraps(i int) bool {
	return i+1 < len(l.lines) && l.lines[i+1].start == l.lines[i].end
}

// lineEnd is the last rune index on line i. One that wraps ends before its
// last rune, most often a space, as past it is the next line's start.
func (l *textLayout) lineEnd(i int) int {
	ln := l.lines[i]
	if l.wraps(i) {
		return max(ln.start, ln.end-1)
	}
	return ln.end
}

// at is where the rune index is drawn: the left of its line's box at it.
func (l *textLayout) at(index int) (x, y float32) {
	i := l.line(index)
	return l.xOn(i, index), l.y + float32(i*l.lineHeight)
}

// xOn is where the rune index is across line i, which may be its end.
func (l *textLayout) xOn(i, index int) float32 {
	ln := l.lines[i]
	before, _ := textinput.SplitAtRune(ln.text, index-ln.start)
	return l.x + float32(measureText(l.face, before))
}

// runeAt is the rune boundary nearest x, y.
func (l *textLayout) runeAt(x, y float32) int {
	i := clampInt(int(math.Floor(float64(y-l.y)/float64(l.lineHeight))), 0, len(l.lines)-1)
	return l.indexOn(i, x)
}

// indexOn is the rune boundary on line i nearest x.
func (l *textLayout) indexOn(i int, x float32) int {
	ln := l.lines[i]
	return min(ln.start+runeIndexAt(l.face, ln.text, float64(x-l.x)), l.lineEnd(i))
}

// moveLines is the rune index lines lines up or down from index, as near
// across as it is.
func (l *textLayout) moveLines(index, lines int) int {
	x, _ := l.at(index)
	i := l.line(index) + lines
	if i < 0 {
		return 0
	}
	if i >= len(l.lines) {
		return l.lines[len(l.lines)-1].end
	}
	return l.indexOn(i, x)
}

// drawTextSelection draws input's selection under the text.
func (a *App) drawTextSelection(renderer *sdl.Renderer, l *textLayout, input *textInput) {
	start, end, ok := input.SelectionRange()
	if !ok {
		return
	}
	st := a.style(config.ElementInputSelection)
	for i, ln := range l.lines {
		s, e := max(start, ln.start), min(end, ln.end)
		if s > e || s == e && !(s == ln.end && end > ln.end && !l.wraps(i)) {
			continue
		}
		x0, x1 := l.xOn(i, s), l.xOn(i, e)
		if e == ln.end && end > ln.end && !l.wraps(i) {
			x1 += float32(measureText(l.face, " ")) // the line break it runs on past
		}
		y := l.y + float32(i*l.lineHeight)
		a.drawBox(renderer, st, sdl.FRect{X: x0, Y: y, W: max(1, x1-x0), H: float32(l.lineHeight)})
	}
}

// drawTextCursor draws input's cursor over the text. It glides when moved
// through the text, and snaps to where typing or deleting puts it, which
// a glide would only lag behind; key, which holds the text, says which.
func (a *App) drawTextCursor(renderer *sdl.Renderer, l *textLayout, input *textInput, key tweenKey) {
	at, y := l.at(input.Cursor)
	anim := a.viewAnim(key.view, config.MotionCursor, config.MomentChange)
	x := float32(a.glide(key, float64(at), anim))
	st := a.style(config.ElementCursor)
	box := func(x float32) sdl.FRect {
		return sdl.FRect{X: float32(math.Round(float64(x))), Y: y, W: a.lineWidth(st.Width.V), H: float32(l.lineHeight)}
	}
	// Without a glide the cursor where it was goes as the new one comes.
	changeKey := key
	changeKey.sub |= tweenSubChange
	ctx := layerCtx{rect: box(x), side: "bottom", auto: float64(l.lineHeight)}
	in, prev, out, leaving := a.changeLayers(changeKey, int(math.Round(float64(at))), anim, ctx)
	if leaving {
		_ = a.drawLayer(out, box(float32(prev)), func() error { a.drawBox(renderer, st, box(float32(prev))); return nil })
	}
	_ = a.drawLayer(in, box(x), func() error { a.drawBox(renderer, st, box(x)); return nil })
	a.placeTextInputArea(x, y, l.lineHeight)
}

// compose is the text input shows, display, with the input method's
// composition at its cursor while it is the text typed into, and the
// runes the composition takes.
func (a *App) compose(input *textInput, display string) (string, int, int) {
	if a.composition == "" || a.editingInput() != input {
		return display, 0, 0
	}
	left, right := textinput.SplitAtRune(display, input.Cursor)
	return left + a.composition + right, input.Cursor, utf8.RuneCountInString(a.composition)
}

// drawComposition underlines the n runes from start the input method is
// composing.
func (a *App) drawComposition(renderer *sdl.Renderer, l *textLayout, start, n int, clr config.Color) {
	if n == 0 {
		return
	}
	x0, y := l.at(start)
	x1, _ := l.at(start + n)
	st := *a.style(config.ElementCursor)
	st.Fill.V = clr
	a.drawBox(renderer, &st, sdl.FRect{X: x0, Y: y + float32(l.lineHeight) - a.hairline(), W: x1 - x0, H: a.hairline()})
}

// placeTextInputArea tells the input method where the cursor is, so its
// candidates show beside it. onon draws in the renderer's pixels, which
// the window's coordinates the input method takes are fewer of on a
// screen of high density.
func (a *App) placeTextInputArea(x, y float32, height int) {
	if a.window == nil {
		return
	}
	area := textInputArea(x, y, height, windowPixelDensity(a.window))
	if area != a.textInputArea {
		a.textInputArea = area
		sdl.SetTextInputArea(a.window, &a.textInputArea, 0)
	}
}

// handleSDLTextEditing notes the text the input method is composing.
func (a *App) handleSDLTextEditing(e *sdl.TextEditingEvent) {
	a.composition = e.Text()
	a.pendingRedraw = true
}

// pressText puts input's cursor at x, y in its layout, the selection
// stretching to it with extend, as a press or drag of the pointer does.
func pressText(l *textLayout, input *textInput, x, y float32, extend bool) {
	input.SetCursor(l.runeAt(x, y), extend)
}

// textInputArea is the cursor at x, y, height high, in render pixels, as
// the window's coordinates have it at density render pixels to one.
func textInputArea(x, y float32, height int, density float32) sdl.Rect {
	if density <= 0 {
		density = 1
	}
	return sdl.Rect{X: int32(x / density), Y: int32(y / density), W: 1, H: int32(math.Ceil(float64(float32(height) / density)))}
}
