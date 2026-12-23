package viewer

import (
	"math"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// drawLayer runs draw with what it draws, laid out at rect, drawn as l
// says.
func (a *App) drawLayer(l layer, rect sdl.FRect, draw func() error) error {
	t := a.beginLayer(l, rect)
	if t.skip {
		return nil
	}
	err := draw()
	a.endLayer(&t)
	return err
}

// layerToken is what beginLayer put in place, for endLayer to undo.
type layerToken struct {
	skip, active bool
	fade         float64
	// moved: the viewport before, and how many clips there were.
	moved, hadViewport bool
	viewport           sdl.Rect
	clips              int
	clipped            bool
	// scaled: the texture drawn into, the target before, the region of
	// the window it covers, the viewport's corner, and the scale.
	scaled       bool
	tex, target  *sdl.Texture
	x0, y0, w, h int32
	ox, oy       int32
	rect         sdl.FRect
	kx, ky       float32
	// regionX, regionY: the corner of the texture drawn into before.
	regionX, regionY int32
}

// beginLayer starts drawing what is laid out at rect as l says: moved,
// scaled about its centre, cut back and faded, in that order. What it
// draws until endLayer is drawn so; with skip set, nothing need be.
func (a *App) beginLayer(l layer, rect sdl.FRect) (t layerToken) {
	if l == restLayer {
		return t
	}
	kx, ky := l.scale*(1+l.squashX), l.scale*(1+l.squashY)
	if l.opacity <= 0 || kx <= 0 || ky <= 0 || l.clip >= 1 {
		t.skip = true
		return t
	}
	t.active = true
	m := &a.motion
	if x, y := int32(math.Round(l.dx)), int32(math.Round(l.dy)); x != 0 || y != 0 {
		a.beginOffset(&t, x, y)
	}
	// A scale that changes its size by under half a pixel is none: drawn
	// scaled it would be resampled, a little soft, and then sharpen as it
	// settled.
	if math.Abs(kx-1)*float64(rect.W) >= 0.5 || math.Abs(ky-1)*float64(rect.H) >= 0.5 {
		a.beginScaleXY(&t, kx, ky, rect)
	}
	if l.clip > 0 {
		// What shows is the part on the side it comes from.
		shown := rect
		keep := float32(1 - l.clip)
		switch l.clipSide {
		case "top":
			shown.H *= keep
		case "left":
			shown.W *= keep
		case "right":
			shown.X += shown.W * (1 - keep)
			shown.W *= keep
		default:
			shown.Y += shown.H * (1 - keep)
			shown.H *= keep
		}
		a.pushClip(a.renderer, shown)
		t.clipped = true
	}
	t.fade = m.fade
	m.fade = 1 - (1-m.fade)*max(0, min(1, l.opacity))
	return t
}

// endLayer undoes what beginLayer put in place.
func (a *App) endLayer(t *layerToken) {
	if !t.active {
		return
	}
	a.motion.fade = t.fade
	if t.clipped {
		a.popClip(a.renderer)
	}
	if t.scaled {
		a.endScale(t)
	}
	if t.moved {
		a.endOffset(t)
	}
}

// setViewport makes r, in the window, the renderer's viewport, or the
// whole window. Within a scaled layer it is set on the layer's texture,
// moved by the texture's corner.
func (a *App) setViewport(r sdl.Rect, ok bool) {
	m := &a.motion
	m.viewport, m.hasViewport = r, ok
	if a.renderer == nil {
		return
	}
	if !ok && m.regionX == 0 && m.regionY == 0 {
		setRenderViewport(a.renderer, nil)
		return
	}
	if !ok {
		r = sdl.Rect{W: int32(a.winW), H: int32(a.winH)}
	}
	r.X -= m.regionX
	r.Y -= m.regionY
	setRenderViewport(a.renderer, &r)
}

// beginOffset moves what is drawn by x, y, by moving the viewport. The
// clip in place is within the viewport; it stays where it is, so what
// moves is cut by what it moves within, as rows by their list.
func (a *App) beginOffset(t *layerToken, x, y int32) {
	m := &a.motion
	t.moved, t.viewport, t.hadViewport, t.clips = true, m.viewport, m.hasViewport, len(a.clips)
	r := sdl.Rect{W: int32(a.winW), H: int32(a.winH)}
	if m.hasViewport {
		r = m.viewport
	}
	r.X += x
	r.Y += y
	a.setViewport(r, true)
	if n := len(a.clips); n > 0 {
		clip := a.clips[n-1]
		clip.X -= x
		clip.Y -= y
		a.clips = append(a.clips, clip)
		a.setClip(a.renderer, &a.clips[n])
	}
}

func (a *App) endOffset(t *layerToken) {
	a.setViewport(t.viewport, t.hadViewport)
	if n := t.clips; len(a.clips) > n {
		a.clips = a.clips[:n]
		a.setClip(a.renderer, &a.clips[n-1])
	}
}

// layerScale is a layer shown scaled by kx across and ky down about x, y,
// drawn into tex, whose corner is x0, y0 in the window.
type layerScale struct {
	x, y, kx, ky float32
	tex          *sdl.Texture
	x0, y0       int32
}

// layerMargin is how far past a scaled thing's rect its texture reaches,
// in logical pixels, for the shadows drawn round it: as far as a deep
// shadow's blur and offset go, so none is cut off while it moves and then
// shown whole as it settles.
const layerMargin = 128

// beginScaleXY draws what follows into a texture over rect and a margin
// round it, which endScale draws scaled by kx across and ky down about
// rect's centre.
func (a *App) beginScaleXY(t *layerToken, kx, ky float64, rect sdl.FRect) {
	m := &a.motion
	if a.renderer == nil {
		return
	}
	var ox, oy int32
	if m.hasViewport {
		ox, oy = m.viewport.X, m.viewport.Y
	}
	// The part of the window it covers, in the window's pixels.
	margin := a.px(layerMargin)
	x0 := max(0, int32(math.Floor(float64(rect.X-margin)))+ox)
	y0 := max(0, int32(math.Floor(float64(rect.Y-margin)))+oy)
	x1 := min(int32(a.winW), int32(math.Ceil(float64(rect.X+rect.W+margin)))+ox)
	y1 := min(int32(a.winH), int32(math.Ceil(float64(rect.Y+rect.H+margin)))+oy)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	tex := a.layerTexture(m.layerDepth, x1-x0, y1-y0)
	if tex == nil {
		return
	}
	r := a.renderer
	target := getRenderTarget(r)
	if !setRenderTarget(r, tex) {
		return
	}
	*t = layerToken{skip: t.skip, active: t.active, moved: t.moved, hadViewport: t.hadViewport, viewport: t.viewport, clips: t.clips,
		scaled: true, tex: tex, target: target, x0: x0, y0: y0, w: x1 - x0, h: y1 - y0, ox: ox, oy: oy, rect: rect, kx: float32(kx), ky: float32(ky),
		regionX: m.regionX, regionY: m.regionY}
	m.layerDepth++
	m.layersUsed = m.frame
	m.scales = append(m.scales, layerScale{x: rect.X + rect.W/2 + float32(ox), y: rect.Y + rect.H/2 + float32(oy), kx: float32(kx), ky: float32(ky), tex: tex, x0: x0, y0: y0})
	setRenderDrawColor(r, 0, 0, 0, 0)
	renderClear(r)
	m.regionX, m.regionY = x0, y0
	a.setViewport(m.viewport, m.hasViewport)
	if n := len(a.clips); n > 0 {
		a.setClip(r, &a.clips[n-1])
	} else {
		a.setClip(r, nil)
	}
}

func (a *App) endScale(t *layerToken) {
	r := a.renderer
	m := &a.motion
	m.layerDepth--
	m.scales = m.scales[:len(m.scales)-1]
	m.regionX, m.regionY = t.regionX, t.regionY
	setRenderTarget(r, t.target)
	cx, cy, kx, ky := t.rect.X+t.rect.W/2, t.rect.Y+t.rect.H/2, t.kx, t.ky
	left, top := float32(t.x0-t.ox), float32(t.y0-t.oy) // the region's corner within the viewport
	src := sdl.FRect{W: float32(t.w), H: float32(t.h)}
	dst := sdl.FRect{X: cx + (left-cx)*kx, Y: cy + (top-cy)*ky, W: float32(t.w) * kx, H: float32(t.h) * ky}
	renderTexture(r, t.tex, &src, &dst)
}

// layerTexture is a texture at least w by h for scaled layers depth deep
// to draw into, grown as needed up to the window's size.
func (a *App) layerTexture(depth int, w, h int32) *sdl.Texture {
	m := &a.motion
	if a.renderer == nil || depth > 3 {
		return nil
	}
	for len(m.layers) <= depth {
		m.layers = append(m.layers, nil)
	}
	tex := m.layers[depth]
	if tex != nil {
		if tex.W >= w && tex.H >= h {
			return tex
		}
		w, h = max(w, tex.W), max(h, tex.H)
		destroyTexture(tex)
	}
	tex = createTexture(a.renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessTarget, w, h)
	if tex == nil {
		m.layers[depth] = nil
		return nil
	}
	setTextureBlendMode(tex, sdl.BlendModeBlendPremultiplied)
	setTextureScaleMode(tex, sdl.ScaleModeLinear)
	m.layers[depth] = tex
	return tex
}

// releaseLayers frees the textures scaled layers drew into once a frame
// has gone by without one, and frees the pooled tab-switch texture once idle.
func (a *App) releaseLayers() {
	m := &a.motion
	if m.docSwitchTex != nil && m.documentSwitch == nil && !m.docSwitchUsed.IsZero() && m.now.Sub(m.docSwitchUsed) > frameKeep {
		a.releaseDocumentSwitchTexture()
	}
	if len(m.layers) == 0 || m.layersUsed+1 >= m.frame {
		return
	}
	for _, tex := range m.layers {
		if tex != nil {
			destroyTexture(tex)
		}
	}
	m.layers = nil
}

// fadedBy is fade with a further fade to opacity within it.
func fadedBy(fade, opacity float64) float64 { return 1 - (1-fade)*max(0, min(1, opacity)) }

// faded runs draw with what it draws faded to opacity, within any fade
// already in place.
func (a *App) faded(opacity float64, draw func() error) error {
	m := &a.motion
	old := m.fade
	m.fade = fadedBy(old, opacity)
	defer func() { m.fade = old }()
	return draw()
}

// drawScaledPanel is drawLayer for a view's panel: while l scales it, the
// panels' borders are drawn over the layer, sharp round where it has
// scaled them to, rather than scaled with it, soft and faint until it
// settles and they are drawn whole.
func (a *App) drawScaledPanel(renderer *sdl.Renderer, l layer, rect sdl.FRect, draw func() error) error {
	m := &a.motion
	kx, ky := l.scale*(1+l.squashX), l.scale*(1+l.squashY)
	scaled := math.Abs(kx-1)*float64(rect.W) >= 0.5 || math.Abs(ky-1)*float64(rect.H) >= 0.5
	if !scaled || l.clip > 0 || l.opacity <= 0 || kx <= 0 || ky <= 0 || m.deferBorders {
		return a.drawLayer(l, rect, draw)
	}
	m.deferBorders, m.borders = true, m.borders[:0]
	err := a.drawLayer(l, rect, draw)
	m.deferBorders = false
	cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
	k := min(kx, ky)
	for _, b := range m.borders {
		r := sdl.FRect{
			X: cx + (b.rect.X-cx)*float32(kx) + float32(l.dx), Y: cy + (b.rect.Y-cy)*float32(ky) + float32(l.dy),
			W: b.rect.W * float32(kx), H: b.rect.H * float32(ky),
		}
		// Its corners are rounded to a quarter of a pixel, so that a panel
		// growing takes a few masks, there the next time it does, rather
		// than one for every frame.
		st := &m.borderStyle
		*st = b.st
		for i, radius := range st.Radius.V {
			quarter := 1 / (4 * float64(a.px(1)))
			st.Radius.V[i] = math.Round(radius*k/quarter) * quarter
		}
		fade := m.fade
		m.fade = fadedBy(fade, l.opacity)
		a.drawBoxParts(renderer, st, r, boxBorder)
		m.fade = fade
	}
	m.borders = m.borders[:0]
	return err
}
