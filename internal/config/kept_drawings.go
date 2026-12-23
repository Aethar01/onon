package config

import (
	"slices"

	lua "github.com/yuin/gopher-lua"
)

// A theme's draw functions are asked for the same drawings on every frame, and
// Lua allocates for the strings and paths they build each time. So what one
// drew is kept, and drawn again in place of running it, for as long as running
// it would draw the same. It would unless something it goes by changes:
//
//   - the box, element or colour mode, which drawings are kept by;
//   - where the box is, if it reads that;
//   - what text measures, which is measured again;
//   - a variable, which only other Lua changes, so once any has run it is run
//     again;
//   - the time, chance, or the viewer: a function that reads state.time or
//     calls onon, os, io or math.random (see watchLua), or draws what changes
//     by itself, such as a page, is run on every frame.
//
// What this cannot see, such as a function counting its own calls, shows as
// two runs drawing differently. So a drawing is kept once two are the same, and
// run again every second to be sure.

// drawingLasts is how long, in seconds, a drawing is kept before its function
// is run again.
const drawingLasts = 1

const maxKeptDrawings = 256

type drawingKey struct {
	fn      *lua.LFunction
	element Element
	w, h    float64
	alt     bool
}

type keptDrawing struct {
	drawing
	state   DrawState // when it was last run
	luaRuns uint64
	ran     bool // it has been run
	placed  bool // it reads where the box is
	live    bool // it is run on every frame, until other Lua runs
	settled bool // it drew the same twice
	hidden  bool // it goes by what cannot be seen, and is never kept
}

// drawing is what a draw function did to its canvas.
type drawing struct {
	ops   []drawOp
	paths []PathOp // theirs, one after another
}

type drawOpKind byte

const (
	drawDefault drawOpKind = iota
	drawFill
	drawStroke
	drawText
	drawMeasure
	drawSize
	drawClip
	drawUnclip
)

// drawOp is a call to a canvas's method. x, y, w and h are its rect, or the
// size it returned.
type drawOp struct {
	kind       drawOpKind
	path       int // how many of the drawing's path ops are its
	color      Color
	x, y, w, h float64 // w is a stroke's width too
	text       string
	options    TextOptions
}

func (d *drawing) equal(o *drawing) bool {
	return slices.Equal(d.ops, o.ops) && slices.Equal(d.paths, o.paths)
}

func (d *drawing) set(o *drawing) {
	d.ops, d.paths = append(d.ops[:0], o.ops...), append(d.paths[:0], o.paths...)
}

// draw does to canvas what the function did.
func (d *drawing) draw(canvas Canvas) {
	paths := d.paths
	for i := range d.ops {
		op := &d.ops[i]
		path := paths[:op.path]
		paths = paths[op.path:]
		switch op.kind {
		case drawDefault:
			canvas.Default()
		case drawFill:
			canvas.Fill(path, op.color)
		case drawStroke:
			canvas.Stroke(path, op.color, op.w)
		case drawText:
			canvas.Text(op.x, op.y, op.text, op.color, op.options)
		case drawClip:
			canvas.Clip(op.x, op.y, op.w, op.h)
		case drawUnclip:
			canvas.Unclip()
		}
	}
}

// sameSizes reports whether canvas gives the sizes the function was given,
// which the font and the display's scale change.
func (d *drawing) sameSizes(canvas Canvas) bool {
	for i := range d.ops {
		op := &d.ops[i]
		var w, h float64
		switch op.kind {
		case drawText, drawMeasure:
			w, h = canvas.Measure(op.text, op.options)
		case drawSize:
			w, h = canvas.Size()
		default:
			continue
		}
		if w != op.w || h != op.h {
			return false
		}
	}
	return true
}

// drawKept draws with fn or as it drew before.
func (r *Runtime) drawKept(fn *lua.LFunction, canvas Canvas, state DrawState) error {
	key := drawingKey{fn: fn, element: state.Element, w: state.W, h: state.H, alt: state.Alt}
	kept := r.draw.kept[key]
	if kept == nil {
		if r.draw.kept == nil || len(r.draw.kept) >= maxKeptDrawings {
			r.draw.kept = map[drawingKey]*keptDrawing{}
		}
		kept = &keptDrawing{}
		r.draw.kept[key] = kept
	}
	moved := kept.placed && (state.X != kept.state.X || state.Y != kept.state.Y)
	unchanged := kept.luaRuns == r.luaRuns && !moved
	if kept.hidden || kept.live && kept.luaRuns == r.luaRuns {
		_, _, err := r.runDraw(fn, canvas, state, 0)
		return err
	}
	if kept.settled && unchanged {
		if !kept.sameSizes(canvas) {
			unchanged = false
		} else if age := state.Time - kept.state.Time; age >= 0 && age < drawingLasts {
			kept.draw(canvas)
			return nil
		}
	}

	for len(r.draw.recorders) <= r.draw.depth { // a view's own drawing has none
		r.draw.recorders = append(r.draw.recorders, &recorder{})
	}
	rec := r.draw.recorders[r.draw.depth]
	rec.Canvas, rec.reads = canvas, &r.draw.reads
	rec.ops, rec.paths = rec.ops[:0], rec.paths[:0]
	luaRuns := r.luaRuns
	read, _, err := r.runDraw(fn, rec, state, 0)
	rec.Canvas = nil
	if err != nil {
		delete(r.draw.kept, key)
		return err
	}
	same := kept.equal(&rec.drawing)
	kept.hidden = kept.settled && unchanged && !same && !read.changing
	kept.settled = kept.ran && same && !read.changing
	kept.ran = true
	kept.live, kept.placed = read.changing, read.place
	kept.state, kept.luaRuns = state, luaRuns
	if !same {
		kept.set(&rec.drawing)
	}
	return nil
}

// drawReads is what a draw function has read that a drawing is not kept by.
type drawReads struct {
	place    bool // where the box is
	changing bool // what may change from one frame to the next
}

// recorder is a canvas that notes what is drawn on it.
type recorder struct {
	Canvas
	drawing
	reads *drawReads
}

func (c *recorder) add(op drawOp, path []PathOp) {
	op.path = len(path)
	c.ops, c.paths = append(c.ops, op), append(c.paths, path...)
}

func (c *recorder) Default() {
	c.add(drawOp{kind: drawDefault}, nil)
	c.Canvas.Default()
}

func (c *recorder) Fill(path []PathOp, clr Color) {
	c.add(drawOp{kind: drawFill, color: clr}, path)
	c.Canvas.Fill(path, clr)
}

func (c *recorder) Stroke(path []PathOp, clr Color, width float64) {
	c.add(drawOp{kind: drawStroke, color: clr, w: width}, path)
	c.Canvas.Stroke(path, clr, width)
}

func (c *recorder) Text(x, y float64, text string, clr Color, o TextOptions) (float64, float64) {
	w, h := c.Canvas.Text(x, y, text, clr, o)
	c.add(drawOp{kind: drawText, x: x, y: y, w: w, h: h, text: text, color: clr, options: o}, nil)
	return w, h
}

func (c *recorder) Measure(text string, o TextOptions) (float64, float64) {
	w, h := c.Canvas.Measure(text, o)
	c.add(drawOp{kind: drawMeasure, w: w, h: h, text: text, options: o}, nil)
	return w, h
}

func (c *recorder) Size() (float64, float64) {
	w, h := c.Canvas.Size()
	c.add(drawOp{kind: drawSize, w: w, h: h}, nil)
	return w, h
}

func (c *recorder) Clip(x, y, w, h float64) {
	c.add(drawOp{kind: drawClip, x: x, y: y, w: w, h: h}, nil)
	c.Canvas.Clip(x, y, w, h)
}

func (c *recorder) Unclip() {
	c.add(drawOp{kind: drawUnclip}, nil)
	c.Canvas.Unclip()
}

// The rest draw or return what changes by itself.

func (c *recorder) Image(path string, x, y, w, h float64) (float64, float64, error) {
	c.reads.changing = true
	return c.Canvas.Image(path, x, y, w, h)
}

func (c *recorder) Page(page int, x, y, w, h float64, area *PageArea) (float64, float64) {
	c.reads.changing = true
	return c.Canvas.Page(page, x, y, w, h, area)
}

func (c *recorder) DocumentPage(id, page int, x, y, w, h float64) (float64, float64) {
	c.reads.changing = true
	return c.Canvas.DocumentPage(id, page, x, y, w, h)
}

func (c *recorder) Region(id any, x, y, w, h float64) bool {
	c.reads.changing = true
	return c.Canvas.Region(id, x, y, w, h)
}

func (c *recorder) Input(id string, x, y, w float64, o InputOptions) (float64, float64) {
	c.reads.changing = true
	return c.Canvas.Input(id, x, y, w, o)
}

func (c *recorder) Button(id string, x, y, w float64, label string) (float64, float64) {
	c.reads.changing = true
	return c.Canvas.Button(id, x, y, w, label)
}

func (c *recorder) Checkbox(id string, x, y float64, label string, checked bool) (float64, float64) {
	c.reads.changing = true
	return c.Canvas.Checkbox(id, x, y, label, checked)
}

func (c *recorder) Animate(key string, target float64, anim Animation) float64 {
	c.reads.changing = true
	return c.Canvas.Animate(key, target, anim)
}

// watchLua makes the Go functions in v, and in the tables and metatables it
// holds, note that a draw function calling them reads what may change.
func (r *Runtime) watchLua(v lua.LValue) {
	if r == nil {
		return
	}
	seen := map[lua.LValue]bool{}
	var watch func(v lua.LValue)
	watch = func(v lua.LValue) {
		switch v := v.(type) {
		case *lua.LFunction:
			if call := v.GFunction; call != nil && !seen[v] {
				seen[v] = true
				v.GFunction = func(L *lua.LState) int {
					r.draw.reads.changing = true
					return call(L)
				}
			}
		case *lua.LTable:
			if !seen[v] {
				seen[v] = true
				v.ForEach(func(_, field lua.LValue) { watch(field) })
				watch(v.Metatable)
			}
		case *lua.LUserData:
			watch(v.Metatable)
		}
	}
	watch(v)
}
