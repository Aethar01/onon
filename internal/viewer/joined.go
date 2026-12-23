package viewer

import (
	"image/color"
	"math"
	"slices"
	"unsafe"

	"onon/internal/config"
	"onon/internal/mupdf"
	"onon/internal/shader"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// Selected text is drawn as one shape over its lines, which meet halfway
// between them, rounded at the corners where they step in and out. It is
// drawn a line at a time and from small masks of its corners, so that a
// page of it takes no mask the size of the page while it is dragged out.

// joinedLines is a page's selected text: a shape for each run of lines
// written the same way, a page having labels and stamps set across it.
type joinedLines struct {
	key    joinedKey
	shapes []*joinedShape
}

// joinedShape is lines of text joined, in whole output pixels from the top
// left of their page.
type joinedShape struct {
	// slanted is the lines as they are when they run neither along the page
	// nor up or down it. They are filled, and that is all: the masks and
	// shaders the rest is drawn with are of upright boxes.
	slanted [][4]sdl.FPoint
	bounds  sdl.Rect
	boxes   []joinedBox
	notches []joinedCorner // where a line steps in: the corners filled in
	corners []joinedCorner // where it steps out: those rounded off
	edges   [][4]int32     // the straight sides, their inside on the right of the way they run
}

type joinedKey struct {
	quads     *mupdf.Quad
	n         int
	transform pageTransform
	radius    int32
	pad       [2]float64 // past the ends of lines, and above the first and below the last
}

// joinedBox is a line, or a part of one with a gap either side.
type joinedBox struct {
	rect  sdl.Rect
	round [4]int32 // the radii of the corners rounded off, clockwise from the top left
	piece sdl.Rect // with the notches filled in beside it
}

// joinedCorner is a corner at x, y, rounded by r, with dx and dy the way to
// the middle of its arc.
type joinedCorner struct{ x, y, dx, dy, r int32 }

// joinedRow is a line of text while its shape is worked out: its height, and
// the parts of it across. Lines running down the page are turned on their
// side for it.
type joinedRow struct {
	y0, y1 float64
	cells  [][2]float64
	joined bool // to the row before
}

// textDirection is the way a line of text runs across the screen, and the
// way its next line lies.
type textDirection struct{ along, down pathPoint }

// direction is the way quad's text runs, as t shows it. A line within half a
// degree of upright counts as upright.
func direction(quad *mupdf.Quad, t pageTransform) textDirection {
	at := func(from, to mupdf.Point) pathPoint {
		x0, y0 := t.toScreen(from.X, from.Y)
		x1, y1 := t.toScreen(to.X, to.Y)
		return pathPoint{x1 - x0, y1 - y0}
	}
	along, down := at(quad.UL, quad.UR), at(quad.UL, quad.LL)
	length := math.Hypot(along[0], along[1])
	if length < 1e-6 { // no width of its own
		along, length = pathPoint{down[1], -down[0]}, math.Hypot(down[0], down[1])
	}
	if length < 1e-6 {
		return textDirection{pathPoint{1, 0}, pathPoint{0, 1}}
	}
	along = pathPoint{along[0] / length, along[1] / length}
	for i, v := range along {
		if math.Abs(v) < 0.0087 {
			along[i], along[1-i] = 0, math.Copysign(1, along[1-i])
		}
	}
	across := pathPoint{-along[1], along[0]}
	if down[0]*across[0]+down[1]*across[1] < 0 { // seen from behind
		across = pathPoint{along[1], -along[0]}
	}
	return textDirection{along, across}
}

func (d textDirection) upright() bool { return d.along[0] == 0 || d.along[1] == 0 }

// like reports whether lines running as d and e do can be one shape.
func (d textDirection) like(e textDirection) bool {
	return d.along[0]*e.along[0]+d.along[1]*e.along[1] > 0.99996 && d.down[0]*e.down[0]+d.down[1]*e.down[1] > 0
}

// joinLines is the shapes of quads, a page's selected text in the order it is
// read, with corners of radius and pad round it, as joinedKey has it.
func joinLines(quads []mupdf.Quad, t pageTransform, radius int32, pad [2]float64) []*joinedShape {
	var shapes []*joinedShape
	for len(quads) > 0 {
		d := direction(&quads[0], t)
		n := 1
		for n < len(quads) && d.like(direction(&quads[n], t)) {
			n++
		}
		if d.upright() {
			shapes = append(shapes, joinUpright(quads[:n], t, d, radius, pad))
		} else {
			shapes = append(shapes, joinSlanted(quads[:n], t, d, pad))
		}
		quads = quads[n:]
	}
	return shapes
}

// joinSlanted is the shape of lines running as d does.
func joinSlanted(quads []mupdf.Quad, t pageTransform, d textDirection, pad [2]float64) *joinedShape {
	s := &joinedShape{}
	at := func(along, down float64) sdl.FPoint {
		return sdl.FPoint{X: float32(along*d.along[0] + down*d.down[0]), Y: float32(along*d.along[1] + down*d.down[1])}
	}
	for _, row := range joinedRows(quads, t, d.along, d.down, false, pad) {
		for _, c := range row.cells {
			s.slanted = append(s.slanted, [4]sdl.FPoint{at(c[0], row.y0), at(c[1], row.y0), at(c[1], row.y1), at(c[0], row.y1)})
		}
	}
	return s
}

// joinUpright is the shape of lines running as d does, along the page or up
// or down it.
func joinUpright(quads []mupdf.Quad, t pageTransform, d textDirection, radius int32, pad [2]float64) *joinedShape {
	sideways := d.along[0] == 0
	across, down := pathPoint{1, 0}, pathPoint{0, 1}
	if sideways {
		across, down = down, across
	}
	rows := joinedRows(quads, t, across, down, d.down[0]+d.down[1] < 0, pad)
	if radius > 0 {
		evenRows(rows, float64(radius))
	}

	s := &joinedShape{}
	whole := func(v float64) int32 { return int32(math.Round(v)) }
	type span struct{ x0, x1, y0, y1 int32 }
	spans := make([][]span, len(rows))
	for i, row := range rows {
		for _, c := range row.cells {
			p := span{whole(c[0]), whole(c[1]), whole(row.y0), whole(row.y1)}
			if p.x1 > p.x0 && p.y1 > p.y0 {
				spans[i] = append(spans[i], p)
			}
		}
	}
	first := make([]int, len(rows)+1) // each row's first box
	for i := range rows {
		first[i] = len(s.boxes)
		for _, p := range spans[i] {
			r := sdl.Rect{X: p.x0, Y: p.y0, W: p.x1 - p.x0, H: p.y1 - p.y0}
			s.boxes = append(s.boxes, joinedBox{rect: r, piece: r})
		}
	}
	first[len(rows)] = len(s.boxes)
	trims := make([][4]int32, len(s.boxes)) // how much of each box's sides its corners take

	// Along the top and bottom of each box, the outline is what the row
	// there leaves uncovered, a corner at each end of it: the box's own,
	// which steps out, or one where a box of that row steps in from it.
	for i := range rows {
		for _, bottom := range [2]bool{false, true} {
			beside := -1
			if !bottom && rows[i].joined {
				beside = i - 1
			} else if bottom && i+1 < len(rows) && rows[i+1].joined {
				beside = i + 1
			}
			for b := first[i]; b < first[i+1]; b++ {
				box := &s.boxes[b]
				left, right := box.rect.X, box.rect.X+box.rect.W
				y, in := box.rect.Y, int32(1)
				if bottom {
					y, in = y+box.rect.H, -1
				}
				uncovered := func(x0, x1 int32, from, to int) {
					if x1 <= x0 {
						return
					}
					corner := func(x, dx int32, other int) int32 {
						side := box.rect.H
						if other >= 0 {
							side = s.boxes[other].rect.H
						}
						r := max(0, min(radius, (x1-x0)/2, side/2))
						// Clockwise from the top left, as the sides of a box run.
						at := func(right, bottom bool) int {
							switch {
							case !bottom && !right:
								return 0
							case !bottom:
								return 1
							case right:
								return 2
							}
							return 3
						}
						if other < 0 {
							n := at(dx < 0, bottom)
							box.round[n], trims[b][n] = r, r
							s.corners = append(s.corners, joinedCorner{x, y, dx, in, r})
							return r
						}
						// The other box's corner, on the far side of the edge.
						n := at(dx > 0, !bottom)
						trims[other][n] = r
						s.notches = append(s.notches, joinedCorner{x, y, dx, -in, r})
						if r > 0 {
							o := &s.boxes[other]
							o.piece = unionBox(o.piece, squareAt(x, y, dx, -in, r))
						}
						return r
					}
					a, z := corner(x0, 1, from), corner(x1, -1, to)
					switch {
					case x0+a >= x1-z:
					case bottom:
						s.edges = append(s.edges, [4]int32{x1 - z, y, x0 + a, y})
					default:
						s.edges = append(s.edges, [4]int32{x0 + a, y, x1 - z, y})
					}
				}
				at, from := left, -1
				if beside >= 0 {
					for o := first[beside]; o < first[beside+1]; o++ {
						other := s.boxes[o].rect
						if other.X >= right || other.X+other.W <= at {
							continue
						}
						if other.X > at {
							uncovered(at, other.X, from, o)
						}
						at, from = other.X+other.W, o
					}
				}
				uncovered(at, right, from, -1)
			}
		}
	}
	for b := range s.boxes {
		r, trim := s.boxes[b].rect, trims[b]
		if y0, y1 := r.Y+trim[0], r.Y+r.H-trim[3]; y1 > y0 {
			s.edges = append(s.edges, [4]int32{r.X, y1, r.X, y0})
		}
		if y0, y1 := r.Y+trim[1], r.Y+r.H-trim[2]; y1 > y0 {
			s.edges = append(s.edges, [4]int32{r.X + r.W, y0, r.X + r.W, y1})
		}
	}
	if sideways {
		s.turn()
	}
	for i, box := range s.boxes {
		if i == 0 {
			s.bounds = box.rect
		}
		s.bounds = unionBox(s.bounds, box.rect)
	}
	return s
}

// joinedRows groups quads into the lines they are on, those next to each
// other meeting, measured along across and down. backwards is for lines
// that come one above the other.
func joinedRows(quads []mupdf.Quad, t pageTransform, across, down pathPoint, backwards bool, pad [2]float64) []joinedRow {
	var rows []joinedRow
	for i := range quads {
		quad := &quads[i]
		if backwards {
			quad = &quads[len(quads)-1-i]
		}
		x0, y0 := math.Inf(1), math.Inf(1)
		x1, y1 := math.Inf(-1), math.Inf(-1)
		for _, pt := range [4]mupdf.Point{quad.UL, quad.UR, quad.LL, quad.LR} {
			px, py := t.toScreen(pt.X, pt.Y)
			x, y := px*across[0]+py*across[1], px*down[0]+py*down[1]
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
		x0, x1 = x0-pad[0], x1+pad[0]
		if n := len(rows); n > 0 {
			row := &rows[n-1]
			height := min(y1-y0, row.y1-row.y0)
			if min(y1, row.y1)-max(y0, row.y0) > height/2 { // on the same line
				row.y0, row.y1 = min(row.y0, y0), max(row.y1, y1)
				row.cells = append(row.cells, [2]float64{x0, x1})
				continue
			}
		}
		rows = append(rows, joinedRow{y0: y0, y1: y1, cells: [][2]float64{{x0, x1}}})
	}
	for i := range rows {
		row := &rows[i]
		slices.SortFunc(row.cells, func(a, b [2]float64) int {
			if a[0] < b[0] {
				return -1
			}
			return 1
		})
		merged := row.cells[:1]
		for _, c := range row.cells[1:] {
			if last := &merged[len(merged)-1]; c[0] <= last[1]+1 {
				last[1] = max(last[1], c[1])
			} else {
				merged = append(merged, c)
			}
		}
		row.cells = merged
	}
	for i := 1; i < len(rows); i++ {
		above, row := &rows[i-1], &rows[i]
		gap := row.y0 - above.y1
		if row.y0 <= above.y0 || gap > 0.6*min(row.y1-row.y0, above.y1-above.y0) || !cellsMeet(above.cells, row.cells) {
			continue // another column, or a paragraph set apart
		}
		middle := (above.y1 + row.y0) / 2
		above.y1, row.y0, row.joined = middle, middle, true
	}
	for i := range rows {
		if !rows[i].joined {
			rows[i].y0 -= pad[1]
		}
		if i+1 == len(rows) || !rows[i+1].joined {
			rows[i].y1 += pad[1]
		}
	}
	return rows
}

func cellsMeet(a, b [][2]float64) bool {
	for _, c := range a {
		for _, d := range b {
			if c[0] < d[1] && d[0] < c[1] {
				return true
			}
		}
	}
	return false
}

// evenRows lines up the ends of joined lines that differ by less than
// reach, too little to round a step between them.
func evenRows(rows []joinedRow, reach float64) {
	even := func(i int) {
		if !rows[i].joined || len(rows[i].cells) != 1 || len(rows[i-1].cells) != 1 {
			return
		}
		a, b := &rows[i-1].cells[0], &rows[i].cells[0]
		if math.Abs(a[0]-b[0]) <= reach {
			a[0] = min(a[0], b[0])
			b[0] = a[0]
		}
		if math.Abs(a[1]-b[1]) <= reach {
			a[1] = max(a[1], b[1])
			b[1] = a[1]
		}
	}
	for i := 1; i < len(rows); i++ {
		even(i)
	}
	for i := len(rows) - 1; i > 0; i-- {
		even(i)
	}
}

// turn swaps the shape's x and y.
func (s *joinedShape) turn() {
	swap := func(r sdl.Rect) sdl.Rect { return sdl.Rect{X: r.Y, Y: r.X, W: r.H, H: r.W} }
	for i := range s.boxes {
		b := &s.boxes[i]
		b.rect, b.piece = swap(b.rect), swap(b.piece)
		b.round[1], b.round[3] = b.round[3], b.round[1]
	}
	for _, corners := range [2][]joinedCorner{s.notches, s.corners} {
		for i, c := range corners {
			corners[i] = joinedCorner{c.y, c.x, c.dy, c.dx, c.r}
		}
	}
	for i, e := range s.edges {
		s.edges[i] = [4]int32{e[3], e[2], e[1], e[0]} // the other way, to keep its inside on its right
	}
}

func unionBox(a, b sdl.Rect) sdl.Rect {
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return sdl.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// squareAt is the square of side r from x, y the way dx and dy point.
func squareAt(x, y, dx, dy, r int32) sdl.Rect {
	if dx < 0 {
		x -= r
	}
	if dy < 0 {
		y -= r
	}
	return sdl.Rect{X: x, Y: y, W: r, H: r}
}

// drawPageSelection draws a page's selected text, quads, as the theme's
// page_selection, the page's origin being at x, y on screen.
func (a *App) drawPageSelection(renderer *sdl.Renderer, page int, quads []mupdf.Quad, x, y float64) {
	if len(quads) == 0 || !a.pageOnScreen(page, x, y) {
		return
	}
	st := a.style(config.ElementPageSelection)
	border := int32(math.Round(float64(a.lineWidth(st.BorderWidth.V))))
	key := joinedKey{quads: &quads[0], n: len(quads), transform: a.pageTransform(page), radius: int32(a.ipx(st.Radius.V[0]))}
	key.pad = [2]float64{float64(a.px(st.Padding.V.Left)), float64(a.px(st.Padding.V.Top))}
	lines := a.selection.lines[page]
	if lines == nil || lines.key != key {
		if a.selection.lines == nil || len(a.selection.lines) > 16 {
			a.selection.lines = map[int]*joinedLines{}
		}
		lines = &joinedLines{key: key, shapes: joinLines(quads, key.transform, key.radius, key.pad)}
		a.selection.lines[page] = lines
	}
	left, top := int32(math.Round(x)), int32(math.Round(y))
	fill, edge := a.styleColor(st.Fill.V, st.Opacity.V), a.styleColor(st.BorderColor.V, st.Opacity.V)
	for _, s := range lines.shapes {
		if s.slanted == nil {
			a.drawJoinedShader(renderer, &st, s, left, top)
		}
		if fill.A > 0 {
			a.fillJoined(renderer, s, left, top, fill)
		}
		if edge.A > 0 && border > 0 {
			a.drawJoinedBorder(renderer, s, left, top, border, edge)
		}
	}
}

func (a *App) pageOnScreen(page int, x, y float64) bool {
	minX, minY, maxX, maxY := a.quadScreenBounds(boxQuad(a.pageMetrics[page].bounds), page, x, y)
	w, h := a.viewportSize()
	return maxX > 0 && maxY > 0 && minX < float64(w) && minY < float64(h)
}

// onScreen reports whether any of r is in the document's part of the window.
func (a *App) onScreen(r sdl.Rect) bool {
	w, h := a.viewportSize()
	return r.X+r.W > 0 && r.Y+r.H > 0 && r.X < int32(w) && r.Y < int32(h)
}

// fillJoined fills s in clr, multiplied into a light page and added to a
// dark one, so its text stays as sharp as it was.
func (a *App) fillJoined(renderer *sdl.Renderer, s *joinedShape, x, y int32, clr color.RGBA) {
	mode := sdl.BlendMode(sdl.BlendModeMul)
	if !isLight(a.pageBackgroundColor()) {
		mode = sdl.BlendModeAddPremultiplied
		clr.A = uint8(int(clr.A) * 0xa0 / 0xff)
	}
	premultiply := func(v uint8) uint8 { return uint8((int(v)*int(clr.A) + 127) / 255) }
	clr.R, clr.G, clr.B = premultiply(clr.R), premultiply(clr.G), premultiply(clr.B)
	if s.slanted != nil {
		sdl.SetRenderDrawBlendMode(renderer, mode)
		paint := sdl.FColor{R: float32(clr.R) / 255, G: float32(clr.G) / 255, B: float32(clr.B) / 255, A: float32(clr.A) / 255}
		var corners [4]sdl.Vertex
		for _, line := range s.slanted {
			for i, p := range line {
				corners[i] = sdl.Vertex{Position: sdl.FPoint{X: p.X + float32(x), Y: p.Y + float32(y)}, Color: paint}
			}
			sdl.RenderGeometry(renderer, nil, corners[:], slantedTriangles)
		}
		sdl.SetRenderDrawBlendMode(renderer, sdl.BlendModeBlend)
	}
	for i := range s.boxes {
		box := &s.boxes[i]
		r := box.rect
		r.X, r.Y = r.X+x, r.Y+y
		if !a.onScreen(r) {
			continue
		}
		if box.round == [4]int32{} {
			sdl.SetRenderDrawBlendMode(renderer, mode)
			_ = a.fillRect(renderer, sdl.FRect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}, clr)
			sdl.SetRenderDrawBlendMode(renderer, sdl.BlendModeBlend)
			continue
		}
		shape := boxShape{Shape: config.Shape{Kind: "rect"}}
		for j, v := range box.round {
			shape.radius[j] = float32(v)
		}
		a.drawMask(renderer, maskSpec{shape: shape, w: r.W, h: r.H, blend: mode}, r.X, r.Y, clr)
	}
	for _, c := range s.notches {
		r := squareAt(c.x+x, c.y+y, c.dx, c.dy, c.r)
		if c.r > 0 && a.onScreen(r) {
			a.drawMask(renderer, maskSpec{shape: a.cornerShape(c, notchPath(float64(c.r))), w: r.W, h: r.H, blend: mode}, r.X, r.Y, clr)
		}
	}
}

// slantedTriangles are the two triangles a slanted line is drawn as.
var slantedTriangles = []int32{0, 1, 2, 0, 2, 3}

// drawJoinedBorder draws a border width wide just inside s's edge.
func (a *App) drawJoinedBorder(renderer *sdl.Renderer, s *joinedShape, x, y, width int32, clr color.RGBA) {
	sdl.SetRenderDrawBlendMode(renderer, sdl.BlendModeBlend)
	for _, e := range s.edges {
		// Along the edge, on the right of the way it runs. A square corner
		// is the sideways edge's, and is left out of the other.
		r := sdl.Rect{X: min(e[0], e[2]) + x, Y: min(e[1], e[3]) + y, W: abs(e[2] - e[0]), H: abs(e[3] - e[1])}
		switch {
		case e[2] > e[0]:
			r.H = width
		case e[2] < e[0]:
			r.Y, r.H = r.Y-width, width
		case e[3] > e[1]:
			r.X, r.W = r.X-width, width
		default:
			r.W = width
		}
		if r.W == width && e[0] == e[2] {
			for _, c := range s.corners {
				if c.x != e[0] || c.r != 0 {
					continue
				}
				if c.y == min(e[1], e[3]) && c.dy > 0 {
					r.Y, r.H = r.Y+width, r.H-width
				} else if c.y == max(e[1], e[3]) && c.dy < 0 {
					r.H -= width
				}
			}
		}
		if r.W > 0 && r.H > 0 && a.onScreen(r) {
			_ = a.fillRect(renderer, sdl.FRect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}, clr)
		}
	}
	for _, c := range s.corners {
		if r := squareAt(c.x+x, c.y+y, c.dx, c.dy, c.r); c.r > 0 && a.onScreen(r) {
			a.drawMask(renderer, maskSpec{shape: a.cornerShape(c, cornerRing(float64(c.r), float64(width))), w: r.W, h: r.H}, r.X, r.Y, clr)
		}
	}
	for _, c := range s.notches {
		r := squareAt(c.x+x-c.dx*width, c.y+y-c.dy*width, c.dx, c.dy, c.r+width)
		if a.onScreen(r) {
			a.drawMask(renderer, maskSpec{shape: a.cornerShape(c, notchRing(float64(c.r), float64(width))), w: r.W, h: r.H}, r.X, r.Y, clr)
		}
	}
}

func abs(v int32) int32 { return max(v, -v) }

// A quarter circle as a cubic curve: how far its handles reach, for a
// radius of 1.
const arcHandle = 0.5522847498

type pathPoint = [2]float64

// The paths below are of a corner at the top left, its arc's middle being
// below and to the right of it; cornerShape turns them to face as c does.

// notchPath is what lies between a corner and its arc.
func notchPath(r float64) []config.PathOp {
	k := r * (1 - arcHandle)
	return []config.PathOp{moveTo(0, 0), lineTo(r, 0), curveTo(pathPoint{k, 0}, pathPoint{0, k}, pathPoint{0, r}), {Op: 'Z'}}
}

// cornerRing is the border width wide inside a corner's arc.
func cornerRing(r, width float64) []config.PathOp {
	k, inner := r*(1-arcHandle), max(0, r-width)
	in := width + inner*(1-arcHandle)
	if width >= r {
		return []config.PathOp{moveTo(0, r), curveTo(pathPoint{0, k}, pathPoint{k, 0}, pathPoint{r, 0}), lineTo(r, r), {Op: 'Z'}}
	}
	return []config.PathOp{
		moveTo(0, r), curveTo(pathPoint{0, k}, pathPoint{k, 0}, pathPoint{r, 0}),
		lineTo(r, width), curveTo(pathPoint{in, width}, pathPoint{width, in}, pathPoint{width, r}), {Op: 'Z'},
	}
}

// notchRing is the border width wide outside an arc, in a box reaching
// width past the corner.
func notchRing(r, width float64) []config.PathOp {
	outer := r + width
	k, in := outer*(1-arcHandle), width+r*(1-arcHandle)
	return []config.PathOp{
		moveTo(0, outer), curveTo(pathPoint{0, k}, pathPoint{k, 0}, pathPoint{outer, 0}),
		lineTo(outer, width), curveTo(pathPoint{in, width}, pathPoint{width, in}, pathPoint{width, outer}), {Op: 'Z'},
	}
}

func pathPt(x, y float64) config.PathPoint {
	return config.PathPoint{X: config.Length{Px: x}, Y: config.Length{Px: y}}
}

func moveTo(x, y float64) config.PathOp {
	return config.PathOp{Op: 'M', Pts: [3]config.PathPoint{pathPt(x, y)}}
}

func lineTo(x, y float64) config.PathOp {
	return config.PathOp{Op: 'L', Pts: [3]config.PathPoint{pathPt(x, y)}}
}

func curveTo(a, b, to pathPoint) config.PathOp {
	return config.PathOp{Op: 'C', Pts: [3]config.PathPoint{pathPt(a[0], a[1]), pathPt(b[0], b[1]), pathPt(to[0], to[1])}}
}

// cornerShape is path, in output pixels, facing as c does.
func (a *App) cornerShape(c joinedCorner, path []config.PathOp) boxShape {
	for i := range path {
		for j := range path[i].Pts[:opPoints(path[i].Op)] {
			p := &path[i].Pts[j]
			if c.dx < 0 {
				p.X = config.Length{Frac: 1, Px: -p.X.Px}
			}
			if c.dy < 0 {
				p.Y = config.Length{Frac: 1, Px: -p.Y.Px}
			}
		}
	}
	return boxShape{Shape: config.Shape{Kind: "path"}, ops: a.pathKeys.pack(path), scale: 1}
}

// drawJoinedShader draws st's shader, if it has one, over s, cut to it: a
// line at a time, each told of the edges near it.
func (a *App) drawJoinedShader(renderer *sdl.Renderer, st *config.Style, s *joinedShape, x, y int32) {
	program, ok := a.shaderToDraw(renderer, st, true)
	if !ok {
		return
	}
	sh := &a.shaders
	target := sdl.GetRenderTarget(renderer)
	box := s.bounds
	box.X, box.Y = box.X+x, box.Y+y
	var under *sdl.Texture
	area := box
	if program.usage.Backdrop {
		sh.sampled = true
		if program.usage.Beyond {
			// The window whole, so a texture of the same size serves as the
			// selection grows.
			area = sdl.Rect{W: int32(a.winW), H: int32(a.winH)}
			if m := &a.motion; m.hasViewport {
				area.X, area.Y = -m.viewport.X, -m.viewport.Y
			}
		}
		if under = sh.backdrop(renderer, area.W, area.H); under == nil || !a.copyBackdrop(renderer, under, target, area) {
			return
		}
	} else if under = sh.blankTexture(renderer); under == nil {
		return
	}
	uniforms := shader.JoinedUniforms{Uniforms: shader.Uniforms{
		Width: float32(box.W), Height: float32(box.H),
		Time:  sh.time,
		Scale: a.px(1),
		Alt:   a.altColors,
		Backdrop: [4]float32{
			float32(box.X - area.X), float32(area.Y + area.H - box.Y - box.H), float32(area.W), float32(area.H),
		},
	}}
	sdl.SetTextureAlphaMod(under, uint8(255*min(1, st.Opacity.V*(1-a.motion.fade))+0.5))
	for i := range s.boxes {
		piece := s.boxes[i].piece
		dst := sdl.Rect{X: piece.X + x, Y: piece.Y + y, W: piece.W, H: piece.H}
		if !a.onScreen(dst) {
			continue
		}
		state := program.state(renderer, sh.count)
		if state == nil {
			return
		}
		s.near(piece, a.px(shader.JoinedReach), &uniforms)
		data := uniforms.Bytes()
		sdlSetGPURenderStateFragmentUniforms(state, 0, unsafe.Pointer(&data[0]), uint32(len(data)))
		sdlSetGPURenderState(renderer, state)
		sdl.RenderTexture(renderer, under, nil, &sdl.FRect{X: float32(dst.X), Y: float32(dst.Y), W: float32(dst.W), H: float32(dst.H)})
		sdlSetGPURenderState(renderer, nil)
	}
	sh.animated = sh.animated || program.usage.Time
}

// near gives u piece's place in s and the edges and corners within reach of
// it, or within less where there are too many, measured as a shader does:
// from the bottom left of the shape.
func (s *joinedShape) near(piece sdl.Rect, reach float32, u *shader.JoinedUniforms) {
	left, bottom := float32(s.bounds.X), float32(s.bounds.Y+s.bounds.H)
	u.Piece = [4]float32{float32(piece.X) - left, bottom - float32(piece.Y+piece.H), float32(piece.W), float32(piece.H)}
	for ; ; reach /= 2 {
		u.Reach, u.Edges, u.Arcs = reach, u.Edges[:0], u.Arcs[:0]
		within := func(x0, y0, x1, y1 int32) bool {
			dx := max(min(x0, x1)-(piece.X+piece.W), piece.X-max(x0, x1), 0)
			dy := max(min(y0, y1)-(piece.Y+piece.H), piece.Y-max(y0, y1), 0)
			return float32(max(dx, dy)) <= reach
		}
		for _, e := range s.edges {
			if within(e[0], e[1], e[2], e[3]) {
				u.Edges = append(u.Edges, [4]float32{float32(e[0]) - left, bottom - float32(e[1]), float32(e[2]) - left, bottom - float32(e[3])})
			}
		}
		for i, corners := range [2][]joinedCorner{s.corners, s.notches} {
			for _, c := range corners {
				if c.r > 0 && within(c.x, c.y, c.x+c.dx*c.r, c.y+c.dy*c.r) {
					u.Arcs = append(u.Arcs, shader.Arc(float32(c.x)-left, bottom-float32(c.y), float32(c.dx), -float32(c.dy), float32(c.r), i == 1))
				}
			}
		}
		if len(u.Edges) <= shader.MaxJoined && len(u.Arcs) <= shader.MaxJoined || reach < 1 {
			u.Edges, u.Arcs = u.Edges[:min(len(u.Edges), shader.MaxJoined)], u.Arcs[:min(len(u.Arcs), shader.MaxJoined)]
			return
		}
	}
}
