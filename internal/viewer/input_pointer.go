package viewer

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

func (a *App) handleInputMouseButton(e *sdl.MouseButtonEvent) bool {
	if a.mode == modeNormal || e.Button != uint8(sdl.ButtonLeft) {
		return false
	}
	if e.Type == sdl.EventMouseButtonDown {
		pos, ok := a.inputPositionAt(float64(e.X), float64(e.Y), false)
		if !ok {
			return false
		}
		a.editInput(func(input *textInput) {
			input.SetCursor(pos, false)
			input.MouseSelecting = true
		})
		return true
	}
	if e.Type == sdl.EventMouseButtonUp && a.input.MouseSelecting {
		pos, _ := a.inputPositionAt(float64(e.X), float64(e.Y), true)
		a.editInput(func(input *textInput) {
			input.SetCursor(pos, true)
			input.MouseSelecting = false
		})
		return true
	}
	return false
}

func (a *App) handleInputMouseMotion(e *sdl.MouseMotionEvent) bool {
	if a.mode == modeNormal || !a.input.MouseSelecting {
		return false
	}
	if uint32(e.State)&uint32(sdl.ButtonLMask) == 0 {
		a.input.MouseSelecting = false
		return false
	}
	pos, _ := a.inputPositionAt(float64(e.X), float64(e.Y), true)
	a.editInput(func(input *textInput) { input.SetCursor(pos, true) })
	return true
}

func (a *App) inputPositionAt(x, y float64, dragging bool) (int, bool) {
	p := a.promptLayout()
	if p.lines > 0 {
		inside := pointIn(sdl.FPoint{X: float32(x), Y: float32(y)}, p.box)
		return a.promptText.runeAt(float32(x), float32(y)), dragging || inside
	}
	if !dragging && (y < float64(p.box.Y) || y > float64(p.box.Y+p.box.H)) {
		return 0, false
	}
	layout := a.promptTextLayout(p)
	startX := float64(layout.x)
	endX := startX + float64(measureText(a.fontFace, layout.lines[0].text))
	if !dragging && (x < startX-3 || x > inputMaxFloat64(endX+5, startX+8)) {
		return 0, false
	}
	return layout.runeAt(float32(x), layout.y), true
}

// runeIndexAt returns the index of the rune boundary in s nearest x pixels
// from its start, measuring each prefix as measureText would in one pass.
func runeIndexAt(face font.Face, s string, x float64) int {
	var width fixed.Int26_6
	prev, i := rune(-1), 0
	for _, r := range s {
		left := width.Ceil()
		if prev >= 0 {
			width += face.Kern(prev, r)
		}
		advance, _ := face.GlyphAdvance(r)
		width += advance
		if x < float64(left+width.Ceil())/2 {
			return i
		}
		prev = r
		i++
	}
	return i
}

func inputMaxFloat64(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
