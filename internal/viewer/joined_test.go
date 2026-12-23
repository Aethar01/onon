package viewer

import (
	"image/color"
	"testing"
	"unsafe"

	"onon/internal/config"
	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func lineQuads(boxes ...[4]float32) []mupdf.Quad {
	var quads []mupdf.Quad
	for _, b := range boxes {
		quads = append(quads, boxQuad(mupdf.Rect{X0: b[0], Y0: b[1], X1: b[2], Y1: b[3]}))
	}
	return quads
}

// Lines with gaps and overlaps between them, stepping in and out, then a
// table's row under one across it, and a paragraph set apart.
var raggedLines = [][4]float32{
	{60, 10, 180, 22}, {10, 24, 178, 36}, {10, 35, 90, 47},
	{10, 49, 50, 61}, {70, 49, 110, 61}, {10, 63, 150, 75},
	{10, 100, 100, 112},
}

func joinLevel(t *testing.T, quads []mupdf.Quad, transform pageTransform, radius int32, pad [2]float64) *joinedShape {
	t.Helper()
	shapes := joinLines(nil, quads, transform, radius, pad)
	if len(shapes) != 1 || len(shapes[0].slanted) > 0 {
		t.Fatalf("%d shapes, want 1 upright", len(shapes))
	}
	return &shapes[0]
}

func TestSelectedLinesMeet(t *testing.T) {
	s := joinLevel(t, lineQuads(raggedLines...), pageTransform{scale: 1}, 0, [2]float64{})
	want := []sdl.Rect{
		{X: 60, Y: 10, W: 120, H: 13}, {X: 10, Y: 23, W: 168, H: 13}, {X: 10, Y: 36, W: 80, H: 12},
		{X: 10, Y: 48, W: 40, H: 14}, {X: 70, Y: 48, W: 40, H: 14}, {X: 10, Y: 62, W: 140, H: 13},
		{X: 10, Y: 100, W: 90, H: 12},
	}
	if len(s.boxes) != len(want) {
		t.Fatalf("%d boxes, want %d: %+v", len(s.boxes), len(want), s.boxes)
	}
	for i, b := range s.boxes {
		if b.rect != want[i] {
			t.Errorf("box %d is %+v, want %+v", i, b.rect, want[i])
		}
	}
}

func TestColumnsAreNotJoined(t *testing.T) {
	s := joinLevel(t, lineQuads([4]float32{10, 88, 90, 100}, [4]float32{110, 10, 190, 22}), pageTransform{scale: 1}, 4, [2]float64{})
	if s.boxes[0].rect.H != 12 || s.boxes[1].rect.H != 12 || len(s.notches) != 0 {
		t.Fatalf("lines of two columns joined: %+v", s.boxes)
	}
}

// drawnJoined draws s's fill, then its border, over white, returning how
// dark each pixel is after either.
func drawnJoined(t *testing.T, s *joinedShape) (fill, border []uint8) {
	t.Helper()
	const side = 200
	surface := sdl.CreateSurface(side, side, sdl.PixelFormatRGBA32)
	renderer := sdl.CreateSoftwareRenderer(surface)
	defer sdl.DestroySurface(surface)
	defer sdl.DestroyRenderer(renderer)
	app := &App{tab: &tab{}, config: config.Default()}
	app.winW, app.winH, app.renderer = side, side, renderer
	defer app.masks.clear()
	draw := func(f func()) []uint8 {
		sdl.SetRenderDrawColor(renderer, 255, 255, 255, 255)
		sdl.RenderClear(renderer)
		f()
		sdl.FlushRenderer(renderer)
		pix := unsafe.Slice((*uint8)(surface.Pixels), int(surface.H)*int(surface.Pitch))
		out := make([]uint8, side*side)
		for y := range side {
			for x := range side {
				out[y*side+x] = 255 - pix[y*int(surface.Pitch)+4*x]
			}
		}
		return out
	}
	fill = draw(func() { app.fillJoined(renderer, s, 0, 0, color.RGBA{155, 155, 155, 255}) })
	sdl.SetRenderDrawBlendMode(renderer, sdl.BlendModeNone) // whatever was drawn before it
	border = draw(func() { app.drawJoinedBorder(renderer, s, 0, 0, 2, color.RGBA{0, 0, 0, 100}) })
	return fill, border
}

func TestJoinedShapeHasNoSeams(t *testing.T) {
	const side = 200
	quads := lineQuads(raggedLines...)
	for _, radius := range []int32{0, 4, 9} {
		for _, rotation := range []float64{0, 90, 180, 270} {
			transform := newPageTransform(mupdf.Rect{X1: side, Y1: side}, 1, rotation)
			s := joinLevel(t, quads, transform, radius, [2]float64{2, 1})
			fill, border := drawnJoined(t, s)
			filled := 0
			for i, v := range fill {
				// One coat is 100 dark; a second would be more.
				if v > 102 || border[i] > 102 {
					t.Fatalf("radius %d, rotated %v: drawn over twice at %d, %d: fill %d, border %d", radius, rotation, i%side, i/side, v, border[i])
				}
				if border[i] > 60 && v < 30 {
					t.Fatalf("radius %d, rotated %v: border outside the fill at %d, %d", radius, rotation, i%side, i/side)
				}
				filled += int(v)
			}
			var area int
			for _, b := range s.boxes {
				area += int(b.rect.W * b.rect.H)
				middle := (b.rect.Y+b.rect.H/2)*side + b.rect.X + b.rect.W/2
				if fill[middle] < 98 {
					t.Fatalf("radius %d, rotated %v: %+v is not filled", radius, rotation, b.rect)
				}
			}
			for _, sum := range [2]struct {
				corners []joinedCorner
				sign    float64
			}{{s.corners, -1}, {s.notches, 1}} {
				for _, c := range sum.corners {
					area += int(sum.sign * float64(c.r*c.r) * 0.2146) // what an arc cuts off a square
				}
			}
			if off := filled/100 - area; off < -60 || off > 60 {
				t.Errorf("radius %d, rotated %v: %d filled, want %d", radius, rotation, filled/100, area)
			}
		}
	}
}

func TestThemeDrawsSelectedText(t *testing.T) {
	app := caretApp(t, []string{"alpha beta", "gamma delta"})
	tokens(app, "v", "v", "j")
	surface := sdl.CreateSurface(int32(app.winW), int32(app.winH), sdl.PixelFormatRGBA32)
	defer sdl.DestroySurface(surface)
	renderer := sdl.CreateSoftwareRenderer(surface)
	defer sdl.DestroyRenderer(renderer)
	app.config.Theme.Elements[config.ElementPageSelection].Fill = config.Opt[config.Color]{V: config.Color{RGB: [3]uint8{255, 0, 0}, Alpha: 1}, Set: true}
	app.styles = nil
	sdl.SetRenderDrawColor(renderer, 255, 255, 255, 255)
	sdl.RenderClear(renderer)
	part := app.selection.parts[0]
	x, y, _ := app.pageScreenOrigin(part.page)
	app.drawPageSelection(renderer, part, x, y)
	x0, y0, x1, y1 := app.quadScreenBounds(part.quads[0], part.page, x, y)
	got, err := readPixel(renderer, int32((x0+x1)/2), int32((y0+y1)/2))
	if err != nil {
		t.Fatal(err)
	}
	if want := [3]uint8{255, 0, 0}; got != want {
		t.Fatalf("selected text drawn in %v, want the theme's %v", got, want)
	}
}

func TestSlantedLinesAreFilledAlongTheirText(t *testing.T) {
	const side = 200
	quads := lineQuads([4]float32{40, 60, 160, 80}, [4]float32{40, 84, 120, 104})
	for _, rotation := range []float64{30, 45, 100, 200, 315} {
		transform := newPageTransform(mupdf.Rect{X0: 30, Y0: 50, X1: 170, Y1: 150}, 1, rotation)
		shapes := joinLines(nil, quads, transform, 6, [2]float64{})
		if len(shapes) != 1 || len(shapes[0].slanted) != 2 {
			t.Fatalf("at %v: %d shapes", rotation, len(shapes))
		}
		fill, _ := drawnJoined(t, &shapes[0])
		filled, twice := 0, 0
		for _, v := range fill {
			if v > 102 {
				twice++ // a pixel here and there, where two triangles' edges round to it
			}
			filled += int(v)
		}
		if twice > 40 {
			t.Errorf("at %v: %d pixels drawn over twice", rotation, twice)
		}
		// Two lines of 22 high, meeting halfway across a gap of 4.
		if want := (120 + 80) * 22; filled/100 < want-120 || filled/100 > want+120 {
			t.Errorf("at %v: %d filled, want %d", rotation, filled/100, want)
		}
	}
}

func TestTextSetAcrossThePageIsAShapeOfItsOwn(t *testing.T) {
	stamp := mupdf.Quad{UL: mupdf.Point{X: 10, Y: 150}, UR: mupdf.Point{X: 10, Y: 50}, LL: mupdf.Point{X: 22, Y: 150}, LR: mupdf.Point{X: 22, Y: 50}}
	shapes := joinLines(nil, append(lineQuads([4]float32{40, 40, 160, 52}, [4]float32{40, 54, 160, 66}), stamp), pageTransform{scale: 1}, 4, [2]float64{})
	if len(shapes) != 2 || len(shapes[1].slanted) > 0 || shapes[1].boxes[0].rect != (sdl.Rect{X: 10, Y: 50, W: 12, H: 100}) {
		t.Fatalf("%d shapes: %+v", len(shapes), shapes[len(shapes)-1])
	}
}
