package viewer

import (
	"image/color"
	"math"
	"time"

	"onon/internal/config"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// A page with nothing rendered yet shows three ink drops bouncing in its
// middle, squashing as they land and stretching as they fall.
const (
	inkBouncePeriod = 900 * time.Millisecond
	inkDropCount    = 3
	inkSquashWindow = 0.12 // fraction of the cycle either side of landing
	inkEllipseSides = 24
)

// startTime is when onon started, which animations count from.
var startTime = time.Now()

// drawInkLoader draws the loader centred on the page at (x, y) with the
// given on-screen size.
func (a *App) drawInkLoader(renderer *sdl.Renderer, x, y, width, height float64, elapsed time.Duration) {
	st := a.style(config.ElementLoader)
	rect := sdl.FRect{X: float32(x), Y: float32(y), W: float32(width), H: float32(height)}
	ink := a.styleColor(st.Fill.V, st.Opacity.V)
	if !a.drawnByFunction(st) {
		a.drawInkDrops(renderer, x, y, width, height, elapsed, ink)
		return
	}
	a.runElementDraw(renderer, st, rect, boxAll, func() { a.drawInkDrops(renderer, x, y, width, height, elapsed, ink) })
}

// drawInkDrops draws the loader's drops in ink.
func (a *App) drawInkDrops(renderer *sdl.Renderer, x, y, width, height float64, elapsed time.Duration, ink color.RGBA) {
	radius := math.Max(3, math.Min(10, math.Min(width, height)*0.018))
	ground := y + height/2 + radius*2
	bounce := radius * 5
	shadow := ink
	for i := range inkDropCount {
		// Each drop runs a phase behind the last; t is 0 and 1 at landing.
		offset := time.Duration(i) * inkBouncePeriod / 6
		t := math.Mod(float64(elapsed+offset)/float64(inkBouncePeriod), 1)
		lift := 4 * t * (1 - t)
		speed := math.Abs(1 - 2*t)
		squash := math.Max(0, 1-math.Min(t, 1-t)/inkSquashWindow)
		stretch := 0.2 * speed * (1 - squash)
		rx := radius * (1 + 0.35*squash - 0.5*stretch)
		ry := radius * (1 - 0.35*squash + stretch)
		cx := x + width/2 + float64(i-(inkDropCount-1)/2)*radius*3.2

		shadow.A = uint8(float64(ink.A) / 255 * 50 * (1 - 0.7*lift))
		fillEllipse(renderer, cx, ground, radius*(1.2-0.6*lift), radius*0.25, shadow)
		fillEllipse(renderer, cx, ground-ry-lift*bounce, rx, ry, ink)
	}
}

func fillEllipse(renderer *sdl.Renderer, cx, cy, rx, ry float64, clr color.RGBA) {
	fc := sdl.FColor{R: float32(clr.R) / 255, G: float32(clr.G) / 255, B: float32(clr.B) / 255, A: float32(clr.A) / 255}
	var vertices [inkEllipseSides + 1]sdl.Vertex // the last in its middle
	var indices [inkEllipseSides * 3]int32
	vertices[inkEllipseSides] = sdl.Vertex{Position: sdl.FPoint{X: float32(cx), Y: float32(cy)}, Color: fc}
	for i := range inkEllipseSides {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / inkEllipseSides)
		vertices[i] = sdl.Vertex{Position: sdl.FPoint{X: float32(cx + rx*cos), Y: float32(cy + ry*sin)}, Color: fc}
		copy(indices[3*i:], []int32{inkEllipseSides, int32(i), int32((i + 1) % inkEllipseSides)})
	}
	renderGeometry(renderer, nil, vertices[:], indices[:])
}
