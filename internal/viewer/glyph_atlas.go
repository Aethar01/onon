package viewer

import (
	"image"
	"image/color"
	"unicode/utf8"
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

const (
	glyphAtlasSize     = 512
	glyphAtlasMaxPages = 4
	glyphAtlasPadding  = 1
)

type atlasGlyph struct {
	page    int
	u0, v0  float32
	u1, v1  float32
	offX    int
	offY    int
	w, h    int
	advance fixed.Int26_6
	empty   bool
	missing bool
}

type atlasFace struct {
	ascii      [128]atlasGlyph
	asciiReady [128]bool
	other      map[rune]atlasGlyph
}

type glyphAtlasPage struct {
	tex  *sdl.Texture
	penX int
	penY int
	rowH int
}

// glyphAtlas packs rasterized font glyphs into a small set of shared RGBA32
// textures and draws strings via batched SDL_RenderGeometry calls, avoiding
// per-string texture allocation and eviction churn.
type glyphAtlas struct {
	pages    []glyphAtlasPage
	faces    map[font.Face]*atlasFace
	lastFace font.Face
	lastData *atlasFace
	epoch    uint64
	scratch  []byte
	verts    []sdl.Vertex
	indices  []int32
}

func (a *glyphAtlas) clear() {
	for i := range a.pages {
		destroyTexture(a.pages[i].tex)
	}
	a.pages = nil
	a.faces = nil
	a.lastFace = nil
	a.lastData = nil
	a.epoch++
}

func (a *glyphAtlas) faceEntry(face font.Face) *atlasFace {
	if face == a.lastFace && a.lastData != nil {
		return a.lastData
	}
	if a.faces == nil {
		a.faces = map[font.Face]*atlasFace{}
	}
	entry := a.faces[face]
	if entry == nil {
		entry = &atlasFace{}
		a.faces[face] = entry
	}
	a.lastFace = face
	a.lastData = entry
	return entry
}

func (a *glyphAtlas) newPage(renderer *sdl.Renderer) (int, error) {
	tex := sdl.CreateTexture(renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessStatic, glyphAtlasSize, glyphAtlasSize)
	if tex == nil {
		return -1, sdlError("create glyph atlas")
	}
	if !sdl.SetTextureBlendMode(tex, sdl.BlendModeBlendPremultiplied) {
		sdl.DestroyTexture(tex)
		return -1, sdlError("set glyph atlas blend mode")
	}
	if !sdl.SetTextureScaleMode(tex, sdl.ScaleModeNearest) {
		sdl.DestroyTexture(tex)
		return -1, sdlError("set glyph atlas scale mode")
	}
	a.pages = append(a.pages, glyphAtlasPage{
		tex:  tex,
		penX: glyphAtlasPadding,
		penY: glyphAtlasPadding,
	})
	return len(a.pages) - 1, nil
}

func (a *glyphAtlas) allocSlot(renderer *sdl.Renderer, w, h int) (pageIdx, x, y int, err error) {
	if w > glyphAtlasSize-2*glyphAtlasPadding || h > glyphAtlasSize-2*glyphAtlasPadding {
		return -1, 0, 0, nil
	}
	for i := range a.pages {
		p := &a.pages[i]
		if p.penX+w+glyphAtlasPadding <= glyphAtlasSize && p.penY+h+glyphAtlasPadding <= glyphAtlasSize {
			x, y = p.penX, p.penY
			p.penX += w + glyphAtlasPadding
			if h > p.rowH {
				p.rowH = h
			}
			return i, x, y, nil
		}
		nextY := p.penY + p.rowH + glyphAtlasPadding
		if nextY+h+glyphAtlasPadding <= glyphAtlasSize {
			p.penX = glyphAtlasPadding + w + glyphAtlasPadding
			p.penY = nextY
			p.rowH = h
			return i, glyphAtlasPadding, nextY, nil
		}
	}
	if len(a.pages) >= glyphAtlasMaxPages {
		// Atlas is full; reset and start fresh.
		a.clear()
	}
	idx, err := a.newPage(renderer)
	if err != nil {
		return -1, 0, 0, err
	}
	p := &a.pages[idx]
	x, y = p.penX, p.penY
	p.penX += w + glyphAtlasPadding
	p.rowH = h
	return idx, x, y, nil
}

func (a *glyphAtlas) rasterGlyph(renderer *sdl.Renderer, face font.Face, r rune) (atlasGlyph, error) {
	dr, mask, maskp, advance, ok := face.Glyph(fixed.P(0, 0), r)
	if !ok {
		g := atlasGlyph{missing: true, empty: true}
		a.storeGlyph(face, r, g)
		return g, nil
	}
	w, h := dr.Dx(), dr.Dy()
	if w <= 0 || h <= 0 || mask == nil {
		g := atlasGlyph{advance: advance, empty: true}
		a.storeGlyph(face, r, g)
		return g, nil
	}
	pageIdx, px, py, err := a.allocSlot(renderer, w, h)
	if err != nil {
		return atlasGlyph{}, err
	}
	if pageIdx < 0 {
		// Oversized glyph; signal caller to fall back.
		return atlasGlyph{missing: true}, nil
	}
	need := w * h * 4
	if cap(a.scratch) < need {
		a.scratch = make([]byte, need)
	}
	pix := a.scratch[:need]
	if alpha, ok := mask.(*image.Alpha); ok {
		for row := range h {
			srcOff := alpha.PixOffset(maskp.X, maskp.Y+row)
			dstOff := row * w * 4
			for col := range w {
				v := alpha.Pix[srcOff+col]
				pix[dstOff] = v
				pix[dstOff+1] = v
				pix[dstOff+2] = v
				pix[dstOff+3] = v
				dstOff += 4
			}
		}
	} else {
		for row := range h {
			dstOff := row * w * 4
			for col := range w {
				_, _, _, av := mask.At(maskp.X+col, maskp.Y+row).RGBA()
				v := uint8(av >> 8)
				pix[dstOff] = v
				pix[dstOff+1] = v
				pix[dstOff+2] = v
				pix[dstOff+3] = v
				dstOff += 4
			}
		}
	}
	dstRect := sdl.Rect{X: int32(px), Y: int32(py), W: int32(w), H: int32(h)}
	if !sdl.UpdateTexture(a.pages[pageIdx].tex, &dstRect, unsafe.Pointer(&pix[0]), int32(w*4)) {
		return atlasGlyph{}, sdlError("update glyph atlas")
	}
	const inv = 1.0 / float32(glyphAtlasSize)
	g := atlasGlyph{
		page:    pageIdx,
		u0:      float32(px) * inv,
		v0:      float32(py) * inv,
		u1:      float32(px+w) * inv,
		v1:      float32(py+h) * inv,
		offX:    dr.Min.X,
		offY:    dr.Min.Y,
		w:       w,
		h:       h,
		advance: advance,
	}
	a.storeGlyph(face, r, g)
	return g, nil
}

func (a *glyphAtlas) storeGlyph(face font.Face, r rune, g atlasGlyph) {
	entry := a.faceEntry(face)
	if r >= 0 && r < 128 {
		entry.ascii[r] = g
		entry.asciiReady[r] = true
		return
	}
	if entry.other == nil {
		entry.other = map[rune]atlasGlyph{}
	}
	entry.other[r] = g
}

func premultipliedFColor(clr color.Color) sdl.FColor {
	r, g, b, a := clr.RGBA()
	af := float32(a) / 65535.0
	return sdl.FColor{
		R: (float32(r) / 65535.0) * af,
		G: (float32(g) / 65535.0) * af,
		B: (float32(b) / 65535.0) * af,
		A: af,
	}
}

// drawString renders s into renderer using the glyph atlas, returning handled=false
// if any glyph exceeds the atlas page size and requires the legacy per-string path.
func (a *glyphAtlas) drawString(renderer *sdl.Renderer, face font.Face, s string, x, baselineY int, clr color.Color, emboldenShift float32) (bool, error) {
	if s == "" || face == nil {
		return true, nil
	}
	fc := premultipliedFColor(clr)
	flush := func(pageIdx int) error {
		if len(a.verts) == 0 || pageIdx < 0 || pageIdx >= len(a.pages) {
			return nil
		}
		ok := sdl.RenderGeometry(renderer, a.pages[pageIdx].tex, a.verts, a.indices)
		a.verts = a.verts[:0]
		a.indices = a.indices[:0]
		return renderBool(ok, "render text")
	}

	for attempt := range 2 {
		epoch := a.epoch
		entry := a.faceEntry(face)
		a.verts = a.verts[:0]
		a.indices = a.indices[:0]
		activePage := -1
		dot := fixed.I(x)
		prev := rune(-1)
		restarted := false

		for i := 0; i < len(s); {
			var r rune
			if b := s[i]; b < utf8.RuneSelf {
				r = rune(b)
				i++
			} else {
				var size int
				r, size = utf8.DecodeRuneInString(s[i:])
				i += size
			}
			if prev >= 0 {
				dot += face.Kern(prev, r)
			}

			var g atlasGlyph
			var cached bool
			if r >= 0 && r < 128 {
				if entry.asciiReady[r] {
					g = entry.ascii[r]
					cached = true
				}
			} else if entry.other != nil {
				g, cached = entry.other[r]
			}
			if !cached {
				var err error
				g, err = a.rasterGlyph(renderer, face, r)
				if err != nil {
					return true, err
				}
				if g.missing && !g.empty {
					return false, nil
				}
				if a.epoch != epoch {
					// Atlas reset mid-string; restart once from the beginning.
					restarted = true
					break
				}
				entry = a.faceEntry(face)
			}
			if g.missing {
				continue
			}
			if !g.empty {
				if activePage >= 0 && activePage != g.page {
					if err := flush(activePage); err != nil {
						return true, err
					}
				}
				activePage = g.page
				gx := float32(dot.Floor() + g.offX)
				gy := float32(baselineY + g.offY)
				x1, y1 := gx+float32(g.w), gy+float32(g.h)
				base := int32(len(a.verts))
				a.verts = append(a.verts,
					sdl.Vertex{Position: sdl.FPoint{X: gx, Y: gy}, Color: fc, TexCoord: sdl.FPoint{X: g.u0, Y: g.v0}},
					sdl.Vertex{Position: sdl.FPoint{X: x1, Y: gy}, Color: fc, TexCoord: sdl.FPoint{X: g.u1, Y: g.v0}},
					sdl.Vertex{Position: sdl.FPoint{X: x1, Y: y1}, Color: fc, TexCoord: sdl.FPoint{X: g.u1, Y: g.v1}},
					sdl.Vertex{Position: sdl.FPoint{X: gx, Y: y1}, Color: fc, TexCoord: sdl.FPoint{X: g.u0, Y: g.v1}},
				)
				a.indices = append(a.indices, base, base+1, base+2, base, base+2, base+3)
				if emboldenShift > 0 {
					gx2, x2 := gx+emboldenShift, x1+emboldenShift
					base = int32(len(a.verts))
					a.verts = append(a.verts,
						sdl.Vertex{Position: sdl.FPoint{X: gx2, Y: gy}, Color: fc, TexCoord: sdl.FPoint{X: g.u0, Y: g.v0}},
						sdl.Vertex{Position: sdl.FPoint{X: x2, Y: gy}, Color: fc, TexCoord: sdl.FPoint{X: g.u1, Y: g.v0}},
						sdl.Vertex{Position: sdl.FPoint{X: x2, Y: y1}, Color: fc, TexCoord: sdl.FPoint{X: g.u1, Y: g.v1}},
						sdl.Vertex{Position: sdl.FPoint{X: gx2, Y: y1}, Color: fc, TexCoord: sdl.FPoint{X: g.u0, Y: g.v1}},
					)
					a.indices = append(a.indices, base, base+1, base+2, base, base+2, base+3)
				}
			}
			dot += g.advance
			prev = r
		}
		if restarted && attempt == 0 {
			continue
		}
		if err := flush(activePage); err != nil {
			return true, err
		}
		return true, nil
	}
	return true, nil
}
