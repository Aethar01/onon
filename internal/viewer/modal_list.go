package viewer

import (
	"math"
	"strings"
	"unicode/utf8"

	"onon/internal/config"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

const modalScrollbarWidth = 8

// modalListRowHeight is the height of a menu row: a line of text and the
// row's padding above and below it.
func (a *App) modalListRowHeight() int {
	top, _, bottom, _ := a.insets(a.style(config.ElementRow).Padding.V)
	return a.uiLineHeight() + int(math.Round(float64(top+bottom)))
}

// modalListHeaderHeight is the height of a menu's header: a line of text
// and the header's padding above and below it.
func (a *App) modalListHeaderHeight() int {
	top, _, bottom, _ := a.insets(a.style(config.ElementHeader).Padding.V)
	return a.uiLineHeight() + int(math.Round(float64(top+bottom)))
}

// modalListHeadHeight is how far a menu's rows start below its top: the
// panel's padding above the header, and the header.
func (a *App) modalListHeadHeight() int {
	top, _, _, _ := a.insets(a.style(config.ElementPanel).Padding.V)
	return int(math.Round(float64(top))) + a.modalListHeaderHeight()
}

func (a *App) modalListBaselineOffset(rowHeight int) int {
	return (rowHeight + a.fontFace.Metrics().Ascent.Ceil() - a.fontFace.Metrics().Descent.Ceil()) / 2
}

// drawPanel draws a panel styled as element over rect, with drawContent
// clipped to it, and its border over that.
func (a *App) drawPanel(renderer *sdl.Renderer, element config.Element, rect sdl.FRect, drawContent func() error) error {
	st := a.style(element)
	border := a.drawBoxParts(renderer, st, rect, boxBody)
	if err := a.withClip(renderer, rect, drawContent); err != nil {
		return err
	}
	if border {
		if m := &a.motion; m.deferBorders {
			m.borders = append(m.borders, deferredBorder{st: *st, rect: rect})
			return nil
		}
		a.drawBoxParts(renderer, st, rect, boxBorder)
	}
	return nil
}

// drawModalListHeader draws a panel's title at its top, below the panel's
// padding, with detail such as a count after it in the secondary colour.
// While view is in search input mode, its "/" query is highlighted with an
// accent prefix, active text colour, and a text cursor.
func (a *App) drawModalListHeader(renderer *sdl.Renderer, view *uiView, rect sdl.FRect, title, detail string) error {
	st := a.style(config.ElementHeader)
	height := a.modalListHeaderHeight()
	top := rect.Y + float32(a.modalListHeadHeight()-height)
	a.drawBox(renderer, st, sdl.FRect{X: rect.X, Y: top, W: rect.W, H: float32(height)})
	_, padRight, _, padLeft := a.insets(st.Padding.V)
	baseline := int(top) + a.modalListBaselineOffset(height)
	x := int(rect.X + padLeft)
	end := int(rect.X + rect.W - padRight)
	face := a.styleFace(st)
	gap := a.ipx(st.Gap.V)
	title, detail = fitHeader(face, a.fontFace, title, detail, end-x, gap)
	if err := a.drawTextFace(renderer, title, x, baseline, a.textColor(st, false), st.Bold.V); err != nil {
		return err
	}
	if detail == "" {
		return nil
	}
	x += measureText(face, title) + gap
	if view != nil && view.searching && a.keyView() == view {
		return a.drawModalSearchDetail(renderer, view, st, detail, x, baseline)
	}
	return a.drawText(renderer, detail, x, baseline, a.textColor(st, true))
}

// drawModalSearchDetail draws a menu header's detail while search input is
// active, highlighting the "/" prefix and query and placing a cursor at the
// end of the query so input mode stands apart from navigation mode.
func (a *App) drawModalSearchDetail(renderer *sdl.Renderer, view *uiView, st *config.Style, detail string, x, baseline int) error {
	muted := a.textColor(st, true)
	active := a.textColor(st, false)
	promptSt := a.style(config.ElementPrompt)
	promptClr := a.textColor(promptSt, false)

	drawCursor := func(cx int) {
		m := a.fontFace.Metrics()
		ascent := m.Ascent.Ceil()
		lineH := ascent + m.Descent.Ceil()
		cy := float32(baseline - ascent)
		cst := a.style(config.ElementCursor)
		a.drawBox(renderer, cst, sdl.FRect{
			X: float32(cx),
			Y: cy,
			W: a.lineWidth(cst.Width.V),
			H: float32(lineH),
		})
		a.placeTextInputArea(float32(cx), cy, lineH)
	}

	before, prefix, queryText, after, ok := splitSearchDetail(detail, view.query)
	if !ok {
		if err := a.drawText(renderer, detail, x, baseline, active); err != nil {
			return err
		}
		drawCursor(x + measureText(a.fontFace, detail))
		return nil
	}
	if before != "" {
		if err := a.drawText(renderer, before, x, baseline, muted); err != nil {
			return err
		}
		x += measureText(a.fontFace, before)
	}
	if err := a.drawText(renderer, prefix, x, baseline, promptClr); err != nil {
		return err
	}
	x += measureText(a.fontFace, prefix)
	if queryText != "" {
		if err := a.drawText(renderer, queryText, x, baseline, active); err != nil {
			return err
		}
		x += measureText(a.fontFace, queryText)
	}
	drawCursor(x)
	if after != "" {
		if err := a.drawText(renderer, after, x, baseline, muted); err != nil {
			return err
		}
	}
	return nil
}

// splitSearchDetail splits a modal list's detail into the muted text before
// its "/" search query, the "/" prefix, the query text itself, and the muted
// text (such as the match count) after it.
func splitSearchDetail(detail, query string) (before, prefix, text, after string, ok bool) {
	token := "/" + query
	i := strings.LastIndex(detail, token+"  ")
	if i < 0 {
		i = strings.LastIndex(detail, token)
	}
	if i < 0 {
		return "", "", "", "", false
	}
	return detail[:i], "/", query, detail[i+len(token):], true
}

// fitHeader shortens a header's title and detail, drawn in titleFace and
// detailFace gap apart, to fit width. The title gives way first, as the
// detail is short and says something of its own, a count or a mode, but
// keeps a third of the width; then the detail is cut to what is left.
func fitHeader(titleFace, detailFace font.Face, title, detail string, width, gap int) (string, string) {
	if detail == "" {
		return truncateText(titleFace, title, width), ""
	}
	room := max(width-gap-measureText(detailFace, detail), width/3)
	title = truncateText(titleFace, title, room)
	return title, truncateText(detailFace, detail, width-measureText(titleFace, title)-gap)
}

// styleFace is the face st's text is drawn in.
func (a *App) styleFace(st *config.Style) font.Face {
	if st.Bold.V {
		return a.headingFont()
	}
	return a.fontFace
}

// modalListRowAt is the row of a list at x, y, its rows starting head
// pixels below the top of rect.
func (a *App) modalListRowAt(rect sdl.FRect, rows, head, rowHeight, x, y int) (int, bool) {
	if float32(x) < rect.X || float32(x) > rect.X+rect.W || float32(y) < rect.Y || float32(y) > rect.Y+rect.H {
		return 0, false
	}
	if float32(y) < rect.Y+float32(head) {
		return 0, false
	}
	row := (y - int(rect.Y) - head) / rowHeight
	if row < 0 || row >= rows {
		return 0, false
	}
	return row, true
}

// listScrollbarRects is the scrollbar's track and thumb for a list in
// area showing rows of total rows from offset, if it needs one.
func listScrollbarRects(area sdl.FRect, rows, total int, offset float64) (sdl.FRect, sdl.FRect, bool) {
	if rows <= 0 || total <= rows || area.H < 20 {
		return sdl.FRect{}, sdl.FRect{}, false
	}
	track := sdl.FRect{X: area.X + area.W - modalScrollbarWidth - 6, Y: area.Y, W: modalScrollbarWidth, H: area.H}
	thumbH := max(20, track.H*float32(rows)/float32(total))
	maxScroll := max(0, total-rows)
	thumbTravel := track.H - thumbH
	thumbY := track.Y
	if maxScroll > 0 && thumbTravel > 0 {
		thumbY += thumbTravel * float32(clampFloat(offset, 0, float64(maxScroll))) / float32(maxScroll)
	}
	return track, sdl.FRect{X: track.X, Y: thumbY, W: track.W, H: thumbH}, true
}

// modalListScrollbarScrollForY is the offset that puts the thumb at y,
// grabbed dragOffset pixels from its top; it follows the pointer exactly,
// so it may fall part-way into a row.
func modalListScrollbarScrollForY(track, thumb sdl.FRect, rows, total, y, dragOffset int) float64 {
	maxScroll := max(0, total-rows)
	if maxScroll == 0 {
		return 0
	}
	travel := track.H - thumb.H
	if travel <= 0 {
		return 0
	}
	rel := clampFloat(float64(float32(y)-track.Y-float32(dragOffset)), 0, float64(travel))
	return rel / float64(travel) * float64(maxScroll)
}

// modalListScrollForSelection returns the first row to show so the selected
// row has scrollOff rows of context above and below; like vim, a scrollOff of
// half the window or more keeps the selection centred.
func modalListScrollForSelection(scroll, selected, rows, total, scrollOff int) int {
	if rows < 1 {
		rows = 1
	}
	maxScroll := max(0, total-rows)
	scrollOff = max(0, scrollOff)
	if scrollOff*2 >= rows {
		middleRow := (rows - 1) / 2
		return clampInt(selected-middleRow, 0, maxScroll)
	}
	if selected < scroll+scrollOff {
		scroll = selected - scrollOff
	}
	if selected >= scroll+rows-scrollOff {
		scroll = selected - rows + scrollOff + 1
	}
	return clampInt(scroll, 0, maxScroll)
}

// pointInFRect reports whether x, y is in rect, its left and top edges in
// and its right and bottom out, so rects side by side share no point.
func pointInFRect(x, y float32, rect sdl.FRect) bool {
	return x >= rect.X && x < rect.X+rect.W && y >= rect.Y && y < rect.Y+rect.H
}

// drawScrollbarThumb draws thumb as a slim bar set off the right edge of
// panel; the wider track around it is what takes clicks.
func (a *App) drawScrollbarThumb(renderer *sdl.Renderer, panel, thumb sdl.FRect) {
	st := a.style(config.ElementScrollbar)
	_, margin, _, _ := a.insets(st.Margin.V)
	w := max(1, a.px(st.Width.V))
	thumb.X = panel.X + panel.W - margin - w
	thumb.W = w
	a.drawBox(renderer, st, thumb)
}

// truncateModalListText shortens s with an ellipsis to fit maxWidth.
func (a *App) truncateModalListText(s string, maxWidth int) string {
	return truncateText(a.fontFace, s, maxWidth)
}

// truncations are the texts shortened lately. Rows are truncated on every
// frame, to what they were on the last.
var truncations map[truncation]string

type truncation struct {
	face  font.Face
	text  string
	width int
}

// truncateText shortens s with an ellipsis to fit maxWidth.
func truncateText(face font.Face, s string, maxWidth int) string {
	if maxWidth <= 0 || measureText(face, s) <= maxWidth {
		return s
	}
	key := truncation{face, s, maxWidth}
	short, ok := truncations[key]
	if !ok {
		if truncations == nil || len(truncations) >= 1024 {
			truncations = map[truncation]string{}
		}
		short = shortenText(face, s, maxWidth)
		truncations[key] = short
	}
	return short
}

// shortenText is truncateText for a text wider than maxWidth. The cut is found
// in one pass, measuring each prefix with the ellipsis as the drawer would.
func shortenText(face font.Face, s string, maxWidth int) string {
	const ellipsis = "..."
	// The longest prefix, of at least one rune, that fits with the ellipsis.
	dots, limit := font.MeasureString(face, ellipsis), fixed.I(maxWidth)
	var width fixed.Int26_6
	prev, keep := rune(-1), 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if prev >= 0 {
			width += face.Kern(prev, r)
		}
		advance, _ := face.GlyphAdvance(r)
		width += advance
		if keep > 0 && width+face.Kern(r, '.')+dots > limit {
			break
		}
		prev, i = r, i+size
		keep = i
	}
	return s[:keep] + ellipsis
}
