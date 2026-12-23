package viewer

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"

	"onon/internal/mupdf"
)

// A block is the text in the rectangle between the caret and its anchor, such
// as a column of a table.

// leavesBlock reports whether at is off the page of the block being selected.
func (a *App) leavesBlock(at caretPos) bool {
	c := a.caret
	return c.mode == caretSelectingBlock && at.page != c.anchor.page
}

// besideCaret is the motion one character along, by step. In a block it stays
// on the row, going between lines side by side, as the text's order may not.
func (a *App) besideCaret(step int) func(caretPos) (caretPos, bool) {
	if a.caret.mode == caretSelectingBlock {
		return func(p caretPos) (caretPos, bool) { return a.besideOnRow(p, step) }
	}
	if step < 0 {
		return a.prevPos
	}
	return a.nextPos
}

func (a *App) besideOnRow(p caretPos, step int) (caretPos, bool) {
	text := a.caretPage(p.page)
	from := quadEdge(text.chars[p.char].Quad(), 0.5).X
	best, nearest := -1, math.Inf(1)
	for _, line := range text.lines {
		if !line.sameRow(a.lineAt(p)) {
			continue
		}
		for i := line.first; i <= line.last; i++ {
			d := (quadEdge(text.chars[i].Quad(), 0.5).X - from) * float64(step)
			if d > 0 && d < nearest {
				best, nearest = i, d
			}
		}
	}
	return caretPos{p.page, best}, best >= 0
}

// lineBeyondInBlock is lineBeyond by what is above or below on the page, as
// the text's order can run down a table's columns: the nearest line that way
// over or under the caret's, or its column.
func (a *App) lineBeyondInBlock(at caretPos, step int, goal float64) (caretPos, bool) {
	text := a.caretPage(at.page)
	from := a.lineAt(at)
	best, nearest := -1, math.Inf(1)
	for i, line := range text.lines {
		over := line.box.X0 < from.box.X1 && from.box.X0 < line.box.X1 || float64(line.box.X0) <= goal && goal <= float64(line.box.X1)
		if !over || line.sameRow(from) {
			continue
		}
		if d := float64(line.box.Y0+line.box.Y1-from.box.Y0-from.box.Y1) * float64(step); d > 0 && d < nearest {
			best, nearest = i, d
		}
	}
	if best < 0 {
		return at, false
	}
	return caretPos{at.page, text.charNear(text.lines[best], goal)}, true
}

// blockCell is the part of a line that is in a block.
type blockCell struct {
	line   caretLine
	box    mupdf.Rect
	column int
}

// blockQuads appends to quads one for each cell of the block.
func (a *App) blockQuads(quads []mupdf.Quad) []mupdf.Quad {
	a.forEachBlockCell(func(cell blockCell) { quads = append(quads, boxQuad(cell.box)) })
	return quads
}

// blockText is the block's text, with a line for each row and a tab between
// columns.
func (a *App) blockText() string {
	if a.caret == nil {
		return ""
	}
	var cells []blockCell
	a.forEachBlockCell(func(cell blockCell) { cells = append(cells, cell) })
	if len(cells) == 0 {
		return ""
	}
	numberColumns(cells)
	// A table's text can run down its columns, so rows are found by height.
	slices.SortStableFunc(cells, func(l, m blockCell) int { return cmp.Compare(l.line.box.Y0+l.line.box.Y1, m.line.box.Y0+m.line.box.Y1) })
	page, area := a.caretPage(a.caret.at.page), a.blockArea()
	var text, cellText strings.Builder
	for len(cells) > 0 {
		n := 1
		for n < len(cells) && cells[n].line.sameRow(cells[0].line) {
			n++
		}
		row := cells[:n]
		cells = cells[n:]
		slices.SortStableFunc(row, func(l, m blockCell) int { return cmp.Compare(l.box.X0, m.box.X0) })
		if text.Len() > 0 {
			text.WriteByte('\n')
		}
		column := 0
		for i, cell := range row {
			// A tab for each column passed, so that an empty cell keeps its place.
			tabs := cell.column - column
			if i > 0 {
				tabs = max(tabs, 1)
			}
			text.WriteString(strings.Repeat("\t", tabs))
			cellText.Reset()
			for _, ch := range page.chars[cell.line.first : cell.line.last+1] {
				if area.Contains(quadEdge(ch.Quad(), 0.5)) {
					cellText.WriteRune(ch.Rune)
				}
			}
			text.WriteString(strings.TrimSpace(cellText.String()))
			column = cell.column
		}
	}
	return text.String()
}

// blockArea is the rectangle between the caret and its anchor.
func (a *App) blockArea() mupdf.Rect {
	c := a.caret
	area := a.charAt(c.anchor).Quad().Bounds()
	end := a.charAt(c.at).Quad().Bounds()
	if c.hasGoal {
		// On a line too short for the caret to keep its column, the block does.
		end.X0, end.X1 = c.column.X0, c.column.X1
	}
	return unionRect(area, end)
}

// forEachBlockCell visits each line's part in the block, in the text's order,
// but for those of spaces alone. A character is in it if its middle is.
func (a *App) forEachBlockCell(visit func(blockCell)) {
	page, area := a.caretPage(a.caret.at.page), a.blockArea()
	for _, line := range page.lines {
		cell := blockCell{line: line}
		found, blank := false, true
		for _, ch := range page.chars[line.first : line.last+1] {
			if !area.Contains(quadEdge(ch.Quad(), 0.5)) {
				continue
			}
			if found {
				cell.box = unionRect(cell.box, ch.Quad().Bounds())
			} else {
				cell.box = ch.Quad().Bounds()
			}
			found, blank = true, blank && unicode.IsSpace(ch.Rune)
		}
		if !blank {
			visit(cell)
		}
	}
}

// numberColumns gives cells that are above one another the same column.
func numberColumns(cells []blockCell) {
	byX := make([]*blockCell, len(cells))
	for i := range cells {
		byX[i] = &cells[i]
	}
	slices.SortStableFunc(byX, func(l, m *blockCell) int { return cmp.Compare(l.box.X0, m.box.X0) })
	column, end := 0, byX[0].box.X1
	for _, cell := range byX {
		if cell.box.X0 > end {
			column++
		}
		end = max(end, cell.box.X1)
		cell.column = column
	}
}

func unionRect(r, s mupdf.Rect) mupdf.Rect {
	return mupdf.Rect{X0: min(r.X0, s.X0), Y0: min(r.Y0, s.Y0), X1: max(r.X1, s.X1), Y1: max(r.Y1, s.Y1)}
}
