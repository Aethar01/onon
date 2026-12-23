package viewer

import (
	"math"
	"unicode"

	"onon/internal/config"
	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// The caret is a cursor in a page's text, for selecting from the keyboard as
// in Vim's visual mode: it moves alone until selecting starts, then takes the
// selection with it. The actions that scroll move it instead while it is
// there, and it has actions of its own for the rest.

type caretMode int

const (
	caretMoving caretMode = iota
	caretSelecting
	caretSelectingLines
	caretSelectingBlock
)

type caret struct {
	mode   caretMode
	at     caretPos
	anchor caretPos // the other end of the selection
	// goal is the x that moving up and down keeps to, on the page.
	goal    float64
	hasGoal bool
	column  mupdf.Rect // the character goal is the middle of
	pages   map[int]*caretPage
	// last is the page of pages last asked for.
	last     *caretPage
	lastPage int
}

// caretPos is a character of a page's text.
type caretPos struct{ page, char int }

func (p caretPos) before(q caretPos) bool {
	return p.page < q.page || p.page == q.page && p.char < q.char
}

// caretPage is a page's text without its blank lines.
type caretPage struct {
	chars []mupdf.Character // their lines numbered as lines has them
	lines []caretLine
}

func (p *caretPage) lineOf(char int) int { return int(p.chars[char].Line) }

type caretLine struct {
	first, last int // characters, both inclusive
	block       int32
	box         mupdf.Rect
}

// newCaretPage keeps the text in chars, which it takes.
func newCaretPage(chars []mupdf.Character) *caretPage {
	p := &caretPage{chars: chars[:0]}
	for start := 0; start < len(chars); {
		end, blank := start, true
		for ; end < len(chars) && chars[end].Line == chars[start].Line; end++ {
			blank = blank && unicode.IsSpace(chars[end].Rune)
		}
		if !blank {
			line := caretLine{first: len(p.chars), block: chars[start].Block, box: chars[start].Quad().Bounds()}
			for _, ch := range chars[start:end] {
				line.box = unionRect(line.box, ch.Quad().Bounds())
				ch.Line = int32(len(p.lines))
				p.chars = append(p.chars, ch)
			}
			line.last = len(p.chars) - 1
			p.lines = append(p.lines, line)
		}
		start = end
	}
	return p
}

// sameRow reports whether two lines are side by side, as the cells of a table
// are.
func (l caretLine) sameRow(m caretLine) bool {
	apart := math.Abs(float64(l.box.Y0+l.box.Y1-m.box.Y0-m.box.Y1)) / 2
	return apart < float64(max(l.box.Y1-l.box.Y0, m.box.Y1-m.box.Y0))/2
}

// maxCaretPages is how many pages' text is kept for the caret, those nearest
// it. A page of a book takes some 150 KB.
const maxCaretPages = 16

// caretPage returns page's text, which is empty if it cannot be read.
func (a *App) caretPage(page int) *caretPage {
	c := a.caret
	if c.last != nil && c.lastPage == page {
		return c.last // as motions ask for it for every character
	}
	if p, ok := c.pages[page]; ok {
		c.last, c.lastPage = p, page
		return p
	}
	chars, err := a.doc.Characters(page)
	if err != nil {
		a.logf("read text page=%d err=%v", page+1, err)
	}
	p := newCaretPage(chars)
	c.pages[page] = p
	c.last, c.lastPage = p, page
	c.dropFarPages()
	return p
}

// dropFarPages drops the text of the pages furthest from the last one asked
// for, but for as many as are kept. Pages without any take nothing.
func (c *caret) dropFarPages() {
	away := func(page int) int { return max(page-c.lastPage, c.lastPage-page) }
	for {
		with, furthest := 0, c.lastPage
		for page, p := range c.pages {
			if len(p.chars) == 0 {
				continue
			}
			with++
			if away(page) > away(furthest) {
				furthest = page
			}
		}
		if with <= maxCaretPages {
			return
		}
		delete(c.pages, furthest)
	}
}

// selectText runs select_text, select_lines and select_block: it puts the
// caret on the page, or once there starts, changes or stops selecting as mode
// says. What the mouse has selected it takes up at once.
func (a *App) selectText(mode caretMode) {
	taken := a.caret == nil && a.caretFromSelection()
	if a.caret == nil {
		if !a.startCaret() {
			return
		}
		if mode == caretSelecting {
			a.message = ""
			return
		}
	}
	c := a.caret
	switch {
	case c.mode == mode:
		c.mode = caretMoving
		a.clearSelection()
		a.message = ""
		return
	case c.mode == caretMoving && !taken:
		c.anchor = c.at
	}
	c.mode = mode
	switch mode {
	case caretSelectingLines:
		a.message = "selecting lines"
	case caretSelectingBlock:
		a.message = "selecting a block"
		if c.anchor.page != c.at.page {
			c.anchor = c.at // a block is on one page
		}
	default:
		a.message = "selecting"
	}
	a.selectToCaret()
}

// startCaret puts the caret at the current search match if it is on screen,
// or else where select_text_start says.
func (a *App) startCaret() bool {
	if a.doc == nil || a.overview != nil {
		return false
	}
	a.caret = &caret{pages: map[int]*caretPage{}}
	at, found := a.caretStart()
	if !found {
		a.caret = nil
		a.message = "no text on screen"
		return false
	}
	a.clearSelection()
	a.caret.at = at
	if match, ok := a.currentMatchPos(); ok && a.posOnScreen(match) {
		a.caret.at = match
	}
	a.pendingRedraw = true
	return true
}

// caretFromSelection puts the caret at the end the pointer left of what the
// mouse selected, to go on with it from the keyboard, if that end is on
// screen.
func (a *App) caretFromSelection() bool {
	sel := &a.selection
	if a.doc == nil || a.overview != nil || sel.active || len(sel.parts) == 0 {
		return false
	}
	a.caret = &caret{mode: caretMoving, pages: map[int]*caretPage{}}
	start, end := sel.parts[0], sel.parts[len(sel.parts)-1]
	first, ok := a.posNear(start.page, quadEdge(start.quads[0], 0.01))
	last, ok2 := a.posNear(end.page, quadEdge(end.quads[len(end.quads)-1], 0.99))
	if ok && ok2 {
		pressed, _ := a.posNear(sel.anchorPage, sel.anchor)
		released, _ := a.posNear(sel.focusPage, sel.focus)
		if released.before(pressed) {
			first, last = last, first
		}
	}
	if !ok || !ok2 || !a.posOnScreen(last) {
		a.caret = nil
		return false
	}
	a.caret.anchor, a.caret.at = first, last
	return true
}

// caretStart is the text select_text_start has the caret start at, if there is
// any on screen.
func (a *App) caretStart() (at caretPos, found bool) {
	start := a.config.SelectTextStart
	if start == "pointer" {
		if page, point, ok := a.pagePointAtScreen(float64(a.pointer.X), float64(a.pointer.Y)); ok {
			if at, ok = a.posNear(page, point); ok && a.posOnScreen(at) {
				return at, true
			}
		}
	}
	_, viewportH := a.viewportSize()
	nearest := math.Inf(1)
	a.forEachDisplayedPage(0, func(page int, x, y float64) {
		for _, line := range a.caretPage(page).lines {
			if found && start != "middle" {
				return // the first will do
			}
			pos := caretPos{page, line.first}
			if !a.posOnScreen(pos) {
				continue
			}
			_, minY, _, maxY := a.quadScreenBounds(a.charAt(pos).Quad(), page, x, y)
			if d := math.Abs(minY + maxY - float64(viewportH)); d < nearest {
				at, found, nearest = pos, true, d
			}
		}
	})
	return at, found
}

func (a *App) posOnScreen(at caretPos) bool {
	x, y, ok := a.pageScreenOrigin(at.page)
	if !ok {
		return false
	}
	viewportW, viewportH := a.viewportSize()
	minX, minY, maxX, maxY := a.quadScreenBounds(a.charAt(at).Quad(), at.page, x, y)
	return minX >= 0 && minY >= 0 && maxX <= float64(viewportW) && maxY <= float64(viewportH)
}

func (a *App) charAt(at caretPos) *mupdf.Character { return &a.caretPage(at.page).chars[at.char] }

// currentMatchPos is where the current search match starts.
func (a *App) currentMatchPos() (caretPos, bool) {
	if a.search.current < 0 || a.search.current >= len(a.search.order) {
		return caretPos{}, false
	}
	ref := a.search.order[a.search.current]
	hits := a.search.matches[ref.page]
	if ref.hit >= len(hits) || len(hits[ref.hit].Quads) == 0 {
		return caretPos{}, false
	}
	return a.posNear(ref.page, quadEdge(hits[ref.hit].Quads[0], 0.01))
}

// posNear is the character of page closest to point.
func (a *App) posNear(page int, point mupdf.Point) (caretPos, bool) {
	best, nearest := -1, math.Inf(1)
	for i, ch := range a.caretPage(page).chars {
		box := ch.Quad().Bounds()
		dx := max(0, float64(box.X0)-point.X, point.X-float64(box.X1))
		dy := max(0, float64(box.Y0)-point.Y, point.Y-float64(box.Y1))
		if d := dx*dx + dy*dy; d < nearest {
			best, nearest = i, d
		}
	}
	return caretPos{page, best}, best >= 0
}

// quadEdge is the point part of the way along the middle of a quad, from its
// left edge at 0 to its right at 1.
func quadEdge(q mupdf.Quad, part float64) mupdf.Point {
	along := func(ul, ll, ur, lr float64) float64 { return (ul+ll)/2*(1-part) + (ur+lr)/2*part }
	return mupdf.Point{X: along(q.UL.X, q.LL.X, q.UR.X, q.LR.X), Y: along(q.UL.Y, q.LL.Y, q.UR.Y, q.LR.Y)}
}

func (a *App) endCaret() {
	if a.selection.block {
		a.selectedText() // while there is a caret to read it by
	}
	a.caret = nil
	a.pendingRedraw = true
}

// runCaretAction runs an action as the caret has it, reporting false for one
// it leaves to do as it always does.
func (a *App) runCaretAction(action string) bool {
	if move := a.caretMotion(action); move != nil {
		a.moveCaret(move, 1)
		return true
	}
	switch action {
	case "scroll_left":
		a.moveCaret(a.besideCaret(-1), 1)
	case "scroll_right":
		a.moveCaret(a.besideCaret(1), 1)
	case "scroll_down":
		a.moveCaretLines(1, 1)
	case "scroll_up":
		a.moveCaretLines(-1, 1)
	case "half_page_down":
		a.moveCaretLines(1, a.linesInHalfPage())
	case "half_page_up":
		a.moveCaretLines(-1, a.linesInHalfPage())
	case "next_page":
		a.caretToPage(a.caret.at.page+1, 1)
	case "prev_page":
		a.caretToPage(a.caret.at.page-1, -1)
	case "first_page":
		a.recordJump()
		a.caretToPage(0, 1)
	case "last_page":
		a.recordJump()
		if at, ok := a.textPageFrom(a.pageCount-1, -1); ok {
			a.placeCaret(caretPos{at, len(a.caretPage(at).chars) - 1})
		}
	case "swap_ends":
		if c := a.caret; c.mode != caretMoving {
			at := c.anchor
			c.anchor = c.at
			a.placeCaret(at)
		}
	case "copy":
		if a.caret.mode == caretMoving {
			a.message = "nothing selected"
			return true
		}
		a.refreshStaleSelection()
		a.copyPersistentSelectionToClipboard()
		a.endCaret()
		a.clearSelection()
	case "close":
		if a.closeVisitedNote() {
			return true
		}
		// Out of selecting first, as in Vim, then away.
		if a.caret.mode == caretMoving {
			a.endCaret()
		} else {
			a.caret.mode = caretMoving
		}
		a.clearSelection()
		a.message = ""
	case "overview":
		a.endCaret()
		return false
	default:
		return false
	}
	return true
}

// caretKeyActions are what keys bound to actions with no use in text do while
// the caret is there. Only keys: a menu's or a command's action is itself.
var caretKeyActions = map[string]string{
	"reset_zoom": "line_start",
	"outline":    "swap_ends",
	"paste":      "select_block",
}

// runKeyAction runs the action a key sequence is bound to.
func (a *App) runKeyAction(action string) {
	if own, ok := caretKeyActions[action]; ok && a.caret != nil {
		action = own
	}
	a.runAction(action)
}

// caretMotion is the motion of an action that only moves the caret.
func (a *App) caretMotion(action string) func(caretPos) (caretPos, bool) {
	switch action {
	case "next_word":
		return a.nextWord
	case "prev_word":
		return a.prevWord
	case "word_end":
		return a.wordEnd
	case "line_start":
		return func(p caretPos) (caretPos, bool) { return caretPos{p.page, a.lineAt(p).first}, true }
	case "line_end":
		return func(p caretPos) (caretPos, bool) { return caretPos{p.page, a.lineAt(p).last}, true }
	case "next_paragraph":
		return a.nextParagraph
	case "prev_paragraph":
		return a.prevParagraph
	}
	return nil
}

// caretOnly is the handler of an action that does nothing without the caret.
func caretOnly(action string) func(*App) error {
	return do(func(a *App) {
		if a.caret == nil {
			a.message = "no cursor on the page"
			return
		}
		a.runCaretAction(action)
	})
}

// moveCaret moves the caret where move says, count times or as often as it
// can.
func (a *App) moveCaret(move func(caretPos) (caretPos, bool), count int) {
	at, moved := a.caret.at, false
	for range count {
		next, ok := move(at)
		if !ok || a.leavesBlock(next) {
			break
		}
		moved = true
		if next == at {
			break
		}
		at = next
	}
	if moved {
		a.placeCaret(at)
	}
}

// placeCaret puts the caret at a character, bringing it on screen.
func (a *App) placeCaret(at caretPos) {
	if a.leavesBlock(at) {
		a.message = "blocks cannot cross pages"
		return
	}
	a.caret.at, a.caret.hasGoal = at, false
	a.revealCaret()
	a.selectToCaret()
}

// selectToCaret makes the selection run from the anchor to the caret, both
// included.
func (a *App) selectToCaret() {
	c := a.caret
	a.pendingRedraw = true
	if c.mode == caretMoving {
		return
	}
	first, last := c.anchor, c.at
	if last.before(first) {
		first, last = last, first
	}
	if c.mode == caretSelectingLines {
		first.char, last.char = a.lineAt(first).first, a.lineAt(last).last
	}
	a.selection.active, a.selection.mode = false, mupdf.SelectChars
	// Just inside the characters' outer edges, which takes in both.
	a.selection.anchorPage, a.selection.anchor = first.page, quadEdge(a.charAt(first).Quad(), 0.1)
	a.selection.focusPage, a.selection.focus = last.page, quadEdge(a.charAt(last).Quad(), 0.9)
	a.selection.stale = true // extracted once a frame, however far a count moves
}

// revealCaret scrolls the least that shows the caret's character, with a line
// or two around it.
func (a *App) revealCaret() {
	at := a.caret.at
	a.cancelSmoothScroll()
	if a.renderMode == renderSingle && a.rowIndexForPage(a.page) != a.rowIndexForPage(at.page) {
		a.turnToPage(at.page)
	}
	x, y, ok := a.pageScreenOrigin(at.page)
	if !ok {
		return
	}
	viewportW, viewportH := a.viewportSize()
	minX, minY, maxX, maxY := a.quadScreenBounds(a.charAt(at).Quad(), at.page, x, y)
	short := func(low, high, size float64) float64 {
		margin := min(2*(maxY-minY), max(0, size-(high-low))/4)
		switch {
		case low < margin:
			return low - margin
		case high > size-margin:
			return high - size + margin
		}
		return 0
	}
	a.scrollBy(short(minX, maxX, float64(viewportW)), short(minY, maxY, float64(viewportH)))
}

func (a *App) lineAt(at caretPos) caretLine {
	p := a.caretPage(at.page)
	return p.lines[p.lineOf(at.char)]
}

// maxTextlessPages is how many pages without text in a row the caret looks
// past for one with it, as in a scan every page would have to be read.
const maxTextlessPages = 100

// textPageFrom is the first page with text from page on, going by step.
func (a *App) textPageFrom(page, step int) (int, bool) {
	for range maxTextlessPages {
		if page < 0 || page >= a.pageCount {
			return 0, false
		}
		if len(a.caretPage(page).chars) > 0 {
			return page, true
		}
		page += step
	}
	return 0, false
}

func (a *App) caretToPage(page, step int) {
	if page, ok := a.textPageFrom(page, step); ok {
		a.placeCaret(caretPos{page, 0})
	}
}

func (a *App) nextPos(p caretPos) (caretPos, bool) {
	if p.char+1 < len(a.caretPage(p.page).chars) {
		return caretPos{p.page, p.char + 1}, true
	}
	page, ok := a.textPageFrom(p.page+1, 1)
	return caretPos{page, 0}, ok
}

func (a *App) prevPos(p caretPos) (caretPos, bool) {
	if p.char > 0 {
		return caretPos{p.page, p.char - 1}, true
	}
	page, ok := a.textPageFrom(p.page-1, -1)
	if !ok {
		return p, false
	}
	return caretPos{page, len(a.caretPage(page).chars) - 1}, true
}

// Words are runs of letters and digits, or of anything else but spaces, on
// one line, as Vim has them.
const (
	spaceClass = iota
	wordClass
	punctuationClass
)

func (a *App) classAt(p caretPos) int {
	switch r := a.charAt(p).Rune; {
	case unicode.IsSpace(r):
		return spaceClass
	case isWordRune(r) || unicode.IsMark(r):
		return wordClass
	default:
		return punctuationClass
	}
}

// sameWord reports whether two characters next to each other are of a word.
func (a *App) sameWord(p, q caretPos) bool {
	return p.page == q.page && a.classAt(p) == a.classAt(q) && a.caretPage(p.page).lineOf(p.char) == a.caretPage(q.page).lineOf(q.char)
}

// skipSpaces goes by step from p to the first character that is not a space.
func (a *App) skipSpaces(p caretPos, step func(caretPos) (caretPos, bool)) (caretPos, bool) {
	for a.classAt(p) == spaceClass {
		q, ok := step(p)
		if !ok {
			return p, false
		}
		p = q
	}
	return p, true
}

// wordEdge goes by step from p to the last character of its word.
func (a *App) wordEdge(p caretPos, step func(caretPos) (caretPos, bool)) caretPos {
	for {
		q, ok := step(p)
		if !ok || !a.sameWord(p, q) {
			return p
		}
		p = q
	}
}

func (a *App) nextWord(p caretPos) (caretPos, bool) {
	p = a.wordEdge(p, a.nextPos)
	q, ok := a.nextPos(p)
	if !ok {
		return p, true // the end of the last word
	}
	q, _ = a.skipSpaces(q, a.nextPos)
	return q, true
}

func (a *App) prevWord(p caretPos) (caretPos, bool) {
	q, ok := a.prevPos(p)
	if !ok {
		return p, false
	}
	if q, ok = a.skipSpaces(q, a.prevPos); !ok {
		return q, true
	}
	return a.wordEdge(q, a.prevPos), true
}

func (a *App) wordEnd(p caretPos) (caretPos, bool) {
	q, ok := a.nextPos(p)
	if !ok {
		return p, false
	}
	if q, ok = a.skipSpaces(q, a.nextPos); !ok {
		return p, false
	}
	return a.wordEdge(q, a.nextPos), true
}

func (a *App) nextParagraph(p caretPos) (caretPos, bool) {
	text := a.caretPage(p.page)
	for _, line := range text.lines[text.lineOf(p.char):] {
		if line.block != a.lineAt(p).block {
			return caretPos{p.page, line.first}, true
		}
	}
	if page, ok := a.textPageFrom(p.page+1, 1); ok {
		return caretPos{page, 0}, true
	}
	return caretPos{p.page, len(text.chars) - 1}, true
}

// prevParagraph is the start of p's paragraph, or from there of the one
// before.
func (a *App) prevParagraph(p caretPos) (caretPos, bool) {
	if p.char == 0 || a.caretPage(p.page).chars[p.char-1].Block != a.charAt(p).Block {
		q, ok := a.prevPos(p)
		if !ok {
			return p, false
		}
		p = q
	}
	chars := a.caretPage(p.page).chars
	for p.char > 0 && chars[p.char-1].Block == chars[p.char].Block {
		p.char--
	}
	return p, true
}

// linesInHalfPage is how many lines like the caret's half the view holds.
func (a *App) linesInHalfPage() int {
	box := a.lineAt(a.caret.at).box
	return max(1, int(a.halfPage()/max(1, float64(box.Y1-box.Y0)*a.scale)))
}

// moveCaretLines moves the caret count lines down, or up when step is -1,
// keeping to the column it started from.
func (a *App) moveCaretLines(step, count int) {
	c := a.caret
	if !c.hasGoal {
		c.goal, c.column = quadEdge(a.charAt(c.at).Quad(), 0.5).X, a.charAt(c.at).Quad().Bounds()
	}
	beyond := a.lineBeyond
	if c.mode == caretSelectingBlock {
		beyond = a.lineBeyondInBlock
	}
	at := c.at
	for range count {
		next, ok := beyond(at, step, c.goal)
		if !ok {
			break
		}
		at = next
	}
	a.placeCaret(at)
	c.hasGoal = true
}

// lineBeyond is the character nearest goal on the next row of text from at,
// going by step.
func (a *App) lineBeyond(at caretPos, step int, goal float64) (caretPos, bool) {
	text := a.caretPage(at.page)
	from := text.lineOf(at.char)
	i := from + step
	for i >= 0 && i < len(text.lines) && text.lines[i].sameRow(text.lines[from]) {
		i += step
	}
	page := at.page
	if i < 0 || i >= len(text.lines) {
		var ok bool
		if page, ok = a.textPageFrom(at.page+step, step); !ok {
			return at, false
		}
		text = a.caretPage(page)
		i = 0
		if step < 0 {
			i = len(text.lines) - 1
		}
	}
	// Of the lines side by side there, the one nearest.
	away := func(l caretLine) float64 { return max(0, float64(l.box.X0)-goal, goal-float64(l.box.X1)) }
	best := text.lines[i]
	for j := i + step; j >= 0 && j < len(text.lines) && text.lines[j].sameRow(text.lines[i]); j += step {
		if away(text.lines[j]) < away(best) {
			best = text.lines[j]
		}
	}
	return caretPos{page, text.charNear(best, goal)}, true
}

// charNear is the character of line nearest x.
func (p *caretPage) charNear(line caretLine, x float64) int {
	char, nearest := line.first, math.Inf(1)
	for i := line.first; i <= line.last; i++ {
		if d := math.Abs(quadEdge(p.chars[i].Quad(), 0.5).X - x); d < nearest {
			char, nearest = i, d
		}
	}
	return char
}

func (a *App) drawCaret(renderer *sdl.Renderer) {
	if a.caret == nil {
		return
	}
	at := a.caret.at
	x, y, ok := a.pageScreenOrigin(at.page)
	if !ok {
		return
	}
	minX, minY, maxX, maxY := a.quadScreenBounds(a.charAt(at).Quad(), at.page, x, y)
	st := a.style(config.ElementPageCursor)
	// A space can be thin, and some fonts give characters no width at all.
	width := max(maxX-minX, float64(a.px(3)))
	a.drawBox(renderer, st, sdl.FRect{X: float32(minX), Y: float32(minY), W: float32(width), H: float32(maxY - minY)})
}
