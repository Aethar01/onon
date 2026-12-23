package viewer

import (
	"cmp"
	"math"
	"slices"
	"strings"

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
	text   string
	box    mupdf.Rect
	column int
}

// blockSelection is what the block holds: a quad for each cell, and its text
// with a line for each row and a tab between columns.
func (a *App) blockSelection() ([]selectionPart, string) {
	cells := a.blockCells()
	if len(cells) == 0 {
		return nil, ""
	}
	quads := make([]mupdf.Quad, len(cells))
	for i, cell := range cells {
		x0, y0, x1, y1 := float64(cell.box.X0), float64(cell.box.Y0), float64(cell.box.X1), float64(cell.box.Y1)
		quads[i] = mupdf.Quad{
			UL: mupdf.Point{X: x0, Y: y0}, UR: mupdf.Point{X: x1, Y: y0},
			LL: mupdf.Point{X: x0, Y: y1}, LR: mupdf.Point{X: x1, Y: y1},
		}
	}

	numberColumns(cells)
	// A table's text can run down its columns, so rows are found by height.
	slices.SortStableFunc(cells, func(l, m blockCell) int { return cmp.Compare(l.line.box.Y0+l.line.box.Y1, m.line.box.Y0+m.line.box.Y1) })
	var text strings.Builder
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
			text.WriteString(cell.text)
			column = cell.column
		}
	}
	return []selectionPart{{page: a.caret.at.page, quads: quads}}, text.String()
}

// blockCells is each line's part in the block, in the text's order. A
// character is in it if its middle is.
func (a *App) blockCells() []blockCell {
	c := a.caret
	area := a.charAt(c.anchor).Quad().Bounds()
	end := a.charAt(c.at).Quad().Bounds()
	if c.hasGoal {
		// On a line too short for the caret to keep its column, the block does.
		end.X0, end.X1 = c.column.X0, c.column.X1
	}
	area = unionRect(area, end)

	text := a.caretPage(c.at.page)
	var cells []blockCell
	for _, line := range text.lines {
		cell := blockCell{line: line}
		var runes strings.Builder
		for _, ch := range text.chars[line.first : line.last+1] {
			middle := quadEdge(ch.Quad(), 0.5)
			if middle.X < float64(area.X0) || middle.X > float64(area.X1) || middle.Y < float64(area.Y0) || middle.Y > float64(area.Y1) {
				continue
			}
			if runes.Len() == 0 {
				cell.box = ch.Quad().Bounds()
			} else {
				cell.box = unionRect(cell.box, ch.Quad().Bounds())
			}
			runes.WriteRune(ch.Rune)
		}
		if cell.text = strings.TrimSpace(runes.String()); cell.text != "" {
			cells = append(cells, cell)
		}
	}
	return cells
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
