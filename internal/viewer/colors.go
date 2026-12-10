package viewer

import (
	"image"
	"image/color"
	"slices"
	"unsafe"

	"onon/internal/config"
	"onon/internal/platform"
)

var isLittleEndian = func() bool {
	var x uint16 = 1
	return *(*byte)(unsafe.Pointer(&x)) == 1
}()

func (a *App) statusVisible() bool {
	return a.statusBarShown || a.promptInBar()
}

// palette is the theme's colours for the current color mode.
func (a *App) palette() *config.Palette {
	if a.altColors {
		return &a.config.Theme.Alt
	}
	return &a.config.Theme.Palette
}

func (a *App) backgroundColor() color.RGBA {
	if a.presentation != nil {
		return rgb(a.palette().Presentation)
	}
	return rgb(a.palette().Background)
}

func (a *App) pageBackgroundColor() color.RGBA { return rgb(a.palette().Page) }
func (a *App) foregroundColor() color.RGBA     { return rgb(a.palette().Foreground) }
func (a *App) mutedColor() color.RGBA          { return rgb(a.palette().Muted) }
func (a *App) statusBarColor() color.RGBA      { return rgb(a.palette().StatusBar) }

// showWindowColors gives the system's window frame the colours behind
// the pages, on systems that draw one, when they have changed.
func (a *App) showWindowColors(bg color.RGBA) {
	muted := a.mutedColor()
	border := color.RGBA{
		R: mixChannel(muted.R, bg.R, 190),
		G: mixChannel(muted.G, bg.G, 190),
		B: mixChannel(muted.B, bg.B, 190),
		A: 0xff,
	}
	colors := [2]color.RGBA{bg, border}
	if a.window == nil || a.windowColors == colors {
		return
	}
	a.windowColors = colors
	platform.SetWindowColors(a.window, bg, border, !isLight(bg))
}

func rgb(c [3]uint8) color.RGBA {
	return color.RGBA{R: c[0], G: c[1], B: c[2], A: 0xff}
}

// isLight reports whether c is a light colour, one dark text reads on.
func isLight(c color.RGBA) bool {
	return int(c.R)*299+int(c.G)*587+int(c.B)*114 > 128*1000
}

// remapPageColors maps each pixel's luminance onto the fg-bg range, leaving
// pixels inside keep, in img's coordinates, as they are.
func remapPageColors(img *image.RGBA, bg, fg [3]uint8, keep []image.Rectangle) {
	var palette [256]uint32       // packed little-endian RGB (alpha 0)
	var paletteOpaque [256]uint32 // packed little-endian RGBA with alpha 0xff
	for t := range palette {
		r := uint32(mixChannel(fg[0], bg[0], uint8(t)))
		g := uint32(mixChannel(fg[1], bg[1], uint8(t)))
		b := uint32(mixChannel(fg[2], bg[2], uint8(t)))
		rgb := r | g<<8 | b<<16
		palette[t] = rgb
		paletteOpaque[t] = rgb | 0xff000000
	}
	var keepBuf [64]image.Rectangle
	if len(keep) > 1 {
		var sorted []image.Rectangle
		if len(keep) <= len(keepBuf) {
			sorted = keepBuf[:len(keep)]
		} else {
			sorted = make([]image.Rectangle, len(keep))
		}
		copy(sorted, keep)
		slices.SortFunc(sorted, func(a, b image.Rectangle) int { return a.Min.X - b.Min.X })
		keep = sorted
	}
	bounds := img.Bounds()
	w := bounds.Dx()
	if w <= 0 {
		return
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		row := img.Pix[(y-bounds.Min.Y)*img.Stride:]
		if len(keep) == 0 {
			remapRun(row, &palette, &paletteOpaque, 0, w)
			continue
		}
		// Remap the runs of the row between the kept rects crossing it.
		x := bounds.Min.X
		for _, r := range keep {
			if y < r.Min.Y || y >= r.Max.Y {
				continue
			}
			remapRun(row, &palette, &paletteOpaque, x-bounds.Min.X, min(r.Min.X, bounds.Max.X)-bounds.Min.X)
			x = max(x, r.Max.X)
		}
		remapRun(row, &palette, &paletteOpaque, x-bounds.Min.X, w)
	}
}

// remapRun remaps the pixels from index from to index to of row.
func remapRun(row []uint8, palette, paletteOpaque *[256]uint32, from, to int) {
	if from >= to {
		return
	}
	if isLittleEndian && uintptr(unsafe.Pointer(&row[0]))&3 == 0 {
		pix32 := unsafe.Slice((*uint32)(unsafe.Pointer(&row[0])), to)[from:to]
		i := 0
		n := len(pix32)
		for ; i+4 <= n; i += 4 {
			p0, p1, p2, p3 := pix32[i], pix32[i+1], pix32[i+2], pix32[i+3]
			if p0 == p1 && p1 == p2 && p2 == p3 {
				if a := p0 & 0xff000000; a != 0 {
					lum := ((p0&0xff)*77 + ((p0>>8)&0xff)*150 + ((p0>>16)&0xff)*29) >> 8
					out := palette[lum] | a
					pix32[i], pix32[i+1], pix32[i+2], pix32[i+3] = out, out, out, out
				}
				continue
			}
			if (p0&p1&p2&p3)&0xff000000 == 0xff000000 {
				l0 := ((p0&0xff)*77 + ((p0>>8)&0xff)*150 + ((p0>>16)&0xff)*29) >> 8
				l1 := ((p1&0xff)*77 + ((p1>>8)&0xff)*150 + ((p1>>16)&0xff)*29) >> 8
				l2 := ((p2&0xff)*77 + ((p2>>8)&0xff)*150 + ((p2>>16)&0xff)*29) >> 8
				l3 := ((p3&0xff)*77 + ((p3>>8)&0xff)*150 + ((p3>>16)&0xff)*29) >> 8
				pix32[i] = paletteOpaque[l0]
				pix32[i+1] = paletteOpaque[l1]
				pix32[i+2] = paletteOpaque[l2]
				pix32[i+3] = paletteOpaque[l3]
				continue
			}
			for j := i; j < i+4; j++ {
				p := pix32[j]
				if a := p & 0xff000000; a != 0 {
					lum := ((p&0xff)*77 + ((p>>8)&0xff)*150 + ((p>>16)&0xff)*29) >> 8
					pix32[j] = palette[lum] | a
				}
			}
		}
		for ; i < n; i++ {
			p := pix32[i]
			if a := p & 0xff000000; a != 0 {
				lum := ((p&0xff)*77 + ((p>>8)&0xff)*150 + ((p>>16)&0xff)*29) >> 8
				pix32[i] = palette[lum] | a
			}
		}
		return
	}
	for i := from * 4; i < to*4; i += 4 {
		px := row[i : i+4 : i+4]
		if px[3] == 0 {
			continue
		}
		lum := (uint32(px[0])*77 + uint32(px[1])*150 + uint32(px[2])*29) >> 8
		c := palette[lum]
		px[0], px[1], px[2] = uint8(c), uint8(c>>8), uint8(c>>16)
	}
}

func mixChannel(fg, bg, t uint8) uint8 {
	return uint8((uint16(fg)*(255-uint16(t)) + uint16(bg)*uint16(t)) / 255)
}
