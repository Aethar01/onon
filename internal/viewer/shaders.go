package viewer

import (
	"fmt"
	"image/color"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"onon/internal/config"
	"onon/internal/platform"
	"onon/internal/shader"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// A theme's shader is a GLSL fragment shader drawn in an element's box,
// under its fill, with what is behind the box to draw from. SDL runs one
// only on its gpu renderer. A shader that samples what is behind it needs
// the frame drawn into a texture of its own, which its box is copied out
// of and which is drawn to the window once done; so a frame is drawn that
// way only while such a shader is in view. Other renderers draw the
// element without its shader.
//
// Shaders are kept cheap: they compile off the drawing thread, as soon as
// the theme is loaded, and are cached on disk; each box drawn in a frame
// has its uniforms in a render state of its own, so boxes are not flushed
// to the GPU one at a time; and a shader that reads iTime animates no
// faster than shader_fps, and not at all in a window that cannot be seen.

// SDL's functions for a fragment shader of one's own, which the binding
// leaves out.
var (
	sdlCreateGPURenderState   func(*sdl.Renderer, *sdl.GPURenderStateCreateInfo) unsafe.Pointer
	sdlDestroyGPURenderState  func(unsafe.Pointer)
	sdlComposeCustomBlendMode func(sdl.BlendFactor, sdl.BlendFactor, sdl.BlendOperation, sdl.BlendFactor, sdl.BlendFactor, sdl.BlendOperation) sdl.BlendMode
)

// renderStateSymbols loads them, reporting whether the SDL in use has them.
var renderStateSymbols = sync.OnceValue(func() bool {
	for name, dst := range map[string]any{
		"SDL_CreateGPURenderState":   &sdlCreateGPURenderState,
		"SDL_DestroyGPURenderState":  &sdlDestroyGPURenderState,
		"SDL_ComposeCustomBlendMode": &sdlComposeCustomBlendMode,
	} {
		if err := platform.LoadSDLSymbol(name, dst); err != nil {
			log.Printf("shaders unavailable: %s: %v", name, err)
			return false
		}
	}
	for name, dst := range map[string]*uintptr{
		"SDL_SetGPURenderStateFragmentUniforms": &sdlSetGPURenderStateFragmentUniforms,
		"SDL_SetGPURenderState":                 &sdlSetGPURenderState,
		"SDL_RenderTextureAffine":               &sdlRenderTextureAffine,
	} {
		address, err := platform.SDLSymbol(name)
		if err != nil {
			log.Printf("shaders unavailable: %s: %v", name, err)
			return false
		}
		*dst = address
	}
	return true
})

// shaderProgram is a theme's shader, compiled for the renderer.
type shaderProgram struct {
	shader *sdl.GPUShader
	usage  shader.Usage
	// states are render states for the shader, one for each box it draws
	// in a frame: a state's uniforms are sent when the frame is, so boxes
	// sharing one would each have to be sent on their own.
	states []unsafe.Pointer
	frame  uint64 // the frame used counts states for
	used   int
}

// state is a render state for the next box the program draws in frame.
func (p *shaderProgram) state(renderer *sdl.Renderer, frame uint64) unsafe.Pointer {
	if p.frame != frame {
		p.frame, p.used = frame, 0
	}
	if p.used == len(p.states) {
		state := sdlCreateGPURenderState(renderer, &sdl.GPURenderStateCreateInfo{FragmentShader: p.shader})
		if state == nil {
			return nil
		}
		p.states = append(p.states, state)
	}
	p.used++
	return p.states[p.used-1]
}

// shaderKey is a shader's file, and whether it is for a joined shape, as
// selected text is, which a shader is told of in another way than a box.
type shaderKey struct {
	path   string
	joined bool
}

// shaderCompiled is a shader compiled off the drawing thread.
type shaderCompiled struct {
	gen     uint64
	key     shaderKey
	format  sdl.GPUShaderFormat
	program shader.Program
	err     error
}

// shaderService runs the theme's shaders.
type shaderService struct {
	// programs are the shaders by file, nil for one that failed; those
	// being compiled are in compiling, until they are found in done.
	programs  map[shaderKey]*shaderProgram
	compiling map[shaderKey]bool
	gen       uint64 // counts resets, so a compile from before one is dropped
	mu        sync.Mutex
	done      []shaderCompiled
	// available is whether renderer, the last asked about, runs shaders.
	renderer  *sdl.Renderer
	available bool
	// active is whether shaders are drawn in the frame being drawn.
	active bool
	// frame is the texture a frame is drawn into, and framing whether the
	// frame being drawn is. It is while needed, which says the last frame
	// drew a shader that samples what is behind it, and missed, that a
	// frame not drawn into it had such a shader come into view.
	frame          *sdl.Texture
	frameW, frameH int32
	framing        bool
	needed, missed bool
	sampled        bool // a shader sampled its backdrop this frame
	lastNeeded     time.Time
	ended          bool
	// backdrops are the textures boxes are copied into, by size, with the
	// frame each was last used on; blank is the texture drawn under a
	// shader that samples nothing.
	backdrops map[[2]int32]*shaderBackdrop
	blank     *sdl.Texture
	joined    shader.JoinedUniforms // the last joined shape's
	count     uint64
	// animated is whether a shader drawn this frame reads the time, and
	// animating whether one in the last frame did, drawn at animatedAt.
	animated, animating bool
	animatedAt          time.Time
	// time is iTime for the frame. It stands still while shaders are held,
	// from heldAt, and held is how long they have been held in all.
	time   float32
	held   time.Duration
	heldAt time.Time
	noted  bool // the renderer was said not to run shaders
}

type shaderBackdrop struct {
	texture *sdl.Texture
	used    uint64
}

// frameKeep is how long the frame's texture is kept after the last frame
// that needed it, so a menu opened again soon does not make it again.
const frameKeep = 5 * time.Second

// shadersAvailable reports whether the renderer runs shaders.
func (a *App) shadersAvailable() bool {
	s := &a.shaders
	if a.renderer != s.renderer {
		s.renderer = a.renderer
		s.available = a.renderer != nil && sdl.GetRendererName(a.renderer) == "gpu" && renderStateSymbols()
	}
	return s.available
}

// themeHasShaders reports whether any element of the theme has a shader.
func (a *App) themeHasShaders() bool {
	for e := range config.ElementCount {
		if a.style(e).Shader.V != "" {
			return true
		}
	}
	return false
}

// shadersOffNote says that the theme's shaders are off, for when it is
// chosen, so it is not left looking plain without a word; "" when there is
// nothing to say.
func (a *App) shadersOffNote() string {
	if a.config.Shaders || !a.themeHasShaders() {
		return ""
	}
	return "its shaders are off (onon.options.shaders)"
}

// shaderFPS is the most frames a second shaders animate at now: none in a
// window that cannot be seen, and fewer, or none, in one without focus.
func (a *App) shaderFPS() int {
	if a.window != nil {
		flags := sdl.GetWindowFlags(a.window)
		if flags&(sdl.WindowHidden|sdl.WindowMinimized|sdl.WindowOccluded) != 0 {
			return 0
		}
		if flags&sdl.WindowInputFocus == 0 {
			return a.config.ShaderFPSUnfocused
		}
	}
	return a.config.ShaderFPS
}

// shaderTime is iTime at now: seconds since onon started, less the time
// shaders were held still, so they go on from where they stopped.
func (s *shaderService) shaderTime(now time.Time, held bool) float32 {
	switch {
	case held && s.heldAt.IsZero():
		s.heldAt = now
	case !held && !s.heldAt.IsZero():
		s.held += now.Sub(s.heldAt)
		s.heldAt = time.Time{}
	}
	if held {
		now = s.heldAt
	}
	return float32((now.Sub(startTime) - s.held).Seconds())
}

// shaderDeadline is when the next frame of an animated shader is due, or
// zero when none is.
func (a *App) shaderDeadline() time.Time {
	s := &a.shaders
	if !s.animating {
		return time.Time{}
	}
	fps := a.shaderFPS()
	if fps <= 0 {
		return time.Time{}
	}
	return s.animatedAt.Add(time.Second / time.Duration(fps))
}

// stepShaderAnimation asks for a frame when an animated shader's is due.
func (a *App) stepShaderAnimation() {
	if due := a.shaderDeadline(); !due.IsZero() && !time.Now().Before(due) {
		a.pendingRedraw = true
	}
}

// expectsBackdropShader reports whether a compiled shader that samples its
// backdrop is attached to an element likely to be drawn this frame, so the
// frame starts in a target texture immediately instead of double-rendering.
func (a *App) expectsBackdropShader() bool {
	s := &a.shaders
	if len(s.programs) == 0 {
		return false
	}
	check := func(e config.Element) bool {
		path := a.style(e).Shader.V
		if path == "" {
			return false
		}
		p := s.programs[shaderKey{path: path}]
		return p != nil && p.usage.Backdrop
	}
	if check(config.ElementPage) || check(config.ElementStatus) || check(config.ElementStatusLeft) || check(config.ElementStatusRight) ||
		check(config.ElementTabBar) || check(config.ElementTab) || check(config.ElementTabSelected) || check(config.ElementTitleBar) {
		return true
	}
	if a.mode != modeNormal && (check(config.ElementPrompt) || check(config.ElementPromptBox)) {
		return true
	}
	if a.activeUIView() != nil || len(a.views.panels) > 0 || len(a.motion.closing) > 0 {
		for _, e := range [...]config.Element{
			config.ElementPanel, config.ElementCompletion, config.ElementHeader,
			config.ElementRow, config.ElementRowSelected, config.ElementButton,
		} {
			if check(e) {
				return true
			}
		}
	}
	return false
}

// beginShaderFrame starts the theme's shaders compiling, and draws the
// frame into a texture if a shader in view samples what is behind it.
func (a *App) beginShaderFrame() {
	s := &a.shaders
	s.count++
	s.animated, s.sampled, s.missed, s.ended, s.active = false, false, false, false, false
	if !a.config.Shaders || !a.requestThemeShaders() {
		s.releaseTextures()
		return
	}
	if !a.shadersAvailable() {
		if !s.noted {
			s.noted = true
			name := "no"
			if a.renderer != nil {
				name = "the " + sdl.GetRendererName(a.renderer)
			}
			a.logf("%s renderer runs no shaders; the theme's are left out", name)
			if a.config.Renderer == "auto" {
				// Shaders were turned on after the renderer was chosen.
				a.message = "restart onon to run theme shaders"
			}
		}
		return
	}
	s.active = true
	now := time.Now()
	s.time = s.shaderTime(now, a.shaderFPS() == 0)
	if !s.needed && a.expectsBackdropShader() {
		s.needed = true
	}
	if !s.needed {
		if s.frame != nil && now.Sub(s.lastNeeded) > frameKeep {
			sdl.DestroyTexture(s.frame)
			s.frame = nil
		}
		return
	}
	w, h := int32(a.winW), int32(a.winH)
	if w <= 0 || h <= 0 {
		return
	}
	if s.frame == nil || s.frameW != w || s.frameH != h {
		if s.frame != nil {
			sdl.DestroyTexture(s.frame)
		}
		s.frame = sdl.CreateTexture(a.renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessTarget, w, h)
		if s.frame == nil {
			return
		}
		s.frameW, s.frameH = w, h
		// It is copied whole, to a shader's backdrop and to the window.
		setTextureBlendMode(s.frame, sdl.BlendModeNone)
		sdl.SetTextureScaleMode(s.frame, sdl.ScaleModeNearest)
	}
	s.framing = setRenderTarget(a.renderer, s.frame)
}

// endShaderFrame draws the frame's texture to the window, if the frame was
// drawn into one, and notes what the next frame needs.
func (a *App) endShaderFrame() {
	s := &a.shaders
	if s.ended {
		return
	}
	s.ended = true
	if s.framing {
		s.framing = false
		setRenderTarget(a.renderer, nil)
		renderTexture(a.renderer, s.frame, nil, nil)
	}
	for size, b := range s.backdrops {
		if s.count-b.used > 60 {
			sdl.DestroyTexture(b.texture)
			delete(s.backdrops, size)
		}
	}
	now := time.Now()
	s.needed = s.sampled || s.missed
	if s.needed {
		s.lastNeeded = now
	}
	if s.animated {
		s.animatedAt = s.nextAnimatedAt(now, a.shaderFPS())
	}
	s.animating = s.animated
}

// nextAnimatedAt is when the frame drawn at now counts as drawn, which the
// next is timed from: when it was due, so frames keep to their rate rather
// than each coming as late as the wait for it ran over; or now, for one
// drawn early, as for something else, or one so late its time is gone.
func (s *shaderService) nextAnimatedAt(now time.Time, fps int) time.Time {
	if !s.animating || fps <= 0 {
		return now
	}
	interval := time.Second / time.Duration(fps)
	due := s.animatedAt.Add(interval)
	if due.After(now) || now.Sub(due) > interval {
		return now
	}
	return due
}

// shaderToDraw is st's shader, for a joined shape or for a box, if there is
// one to draw now.
func (a *App) shaderToDraw(renderer *sdl.Renderer, st *config.Style, joined bool) (*shaderProgram, bool) {
	s := &a.shaders
	if st.Shader.V == "" || !s.active || renderer != a.renderer || st.Opacity.V*(1-a.motion.fade) <= 0 {
		return nil, false
	}
	program := a.shaderProgram(shaderKey{st.Shader.V, joined})
	if program == nil {
		return nil, false // not compiled yet, or failed
	}
	if program.usage.Backdrop && !s.framing {
		s.missed = true // drawn again at once, into a texture
		return nil, false
	}
	return program, true
}

// drawShader draws st's shader, if it has one, over box, cut to shape.
func (a *App) drawShader(renderer *sdl.Renderer, st *config.Style, box sdl.Rect, shape boxShape) {
	program, ok := a.shaderToDraw(renderer, st, false)
	if !ok {
		return
	}
	s := &a.shaders
	alpha := st.Opacity.V * (1 - a.motion.fade)
	samples := program.usage.Backdrop
	state := program.state(renderer, s.count)
	if state == nil {
		return
	}
	target := getRenderTarget(renderer)
	// What the shader is drawn with: what is behind the box, for one that
	// samples it, or a blank texture.
	// One that calls iBackdrop is given what lies round its box too.
	var under *sdl.Texture
	area, left, bottom := box, int32(0), int32(0)
	if samples {
		s.sampled = true
		if program.usage.Beyond {
			area, left, bottom = a.backdropArea(box)
		}
		if under = s.backdrop(renderer, area.W, area.H); under == nil || !a.copyBackdrop(renderer, under, target, area) {
			return
		}
	} else if under = s.blankTexture(renderer); under == nil {
		return
	}

	dst := sdl.FRect{X: float32(box.X), Y: float32(box.Y), W: float32(box.W), H: float32(box.H)}
	// The shader cuts itself to a rect or pill, its corners being in its
	// uniforms. A path it cannot know, so the shader is drawn into a
	// texture of its own, cut to the path's mask there, and then drawn.
	var cut *sdl.Texture
	if shape.Kind == "path" {
		if cut = s.backdrop(renderer, box.W, box.H); cut == nil || !setRenderTarget(renderer, cut) {
			setRenderTarget(renderer, target)
			return
		}
		setRenderDrawColor(renderer, 0, 0, 0, 0)
		renderClear(renderer)
		dst.X, dst.Y = 0, 0
	}

	uniforms := shader.Uniforms{
		Width: float32(box.W), Height: float32(box.H),
		Time:  s.time,
		Scale: a.px(1),
		Alt:   a.altColors,
		// Bottom up, as the shader's coordinates run.
		Backdrop: [4]float32{float32(left), float32(bottom), float32(area.W), float32(area.H)},
	}
	if shape.Kind == "rect" {
		uniforms.Radius = shape.radius
	}
	data := uniforms.Bytes()
	setShaderUniforms(state, data[:])
	setTextureAlphaMod(under, uint8(255*min(1, alpha)+0.5))
	setGPURenderState(renderer, state)
	renderTexture(renderer, under, nil, &dst)
	setGPURenderState(renderer, nil)
	s.animated = s.animated || program.usage.Time
	if cut != nil {
		a.cutToShape(renderer, cut, target, box, shape)
	}
}

// backdropArea is box grown by shader.BackdropReach on each side, as far
// as the window goes, and how far it grew to the left and below.
func (a *App) backdropArea(box sdl.Rect) (area sdl.Rect, left, bottom int32) {
	reach := int32(math.Round(float64(a.px(shader.BackdropReach))))
	// Where the box lies in the window, which the frame covers.
	x, y := box.X, box.Y
	if m := &a.motion; m.hasViewport {
		x += m.viewport.X
		y += m.viewport.Y
	}
	left = max(0, min(reach, x))
	top := max(0, min(reach, y))
	right := max(0, min(reach, int32(a.winW)-(x+box.W)))
	bottom = max(0, min(reach, int32(a.winH)-(y+box.H)))
	return sdl.Rect{X: box.X - left, Y: box.Y - top, W: box.W + left + right, H: box.H + top + bottom}, left, bottom
}

// copyBackdrop copies what the frame has behind box into backdrop, bottom
// up, as a shader's coordinates run, and goes back to drawing to target.
func (a *App) copyBackdrop(renderer *sdl.Renderer, backdrop, target *sdl.Texture, box sdl.Rect) bool {
	s := &a.shaders
	// The box as it lies in the window, which the frame's texture covers.
	src := sdl.FRect{X: float32(box.X), Y: float32(box.Y), W: float32(box.W), H: float32(box.H)}
	m := &a.motion
	if m.hasViewport {
		src.X += float32(m.viewport.X)
		src.Y += float32(m.viewport.Y)
	}
	// A box drawn into a layer shown scaled is over what the scaled box
	// will cover, not what it would at rest. What the layers already hold
	// is behind it too, such as its own shadow, which the frame does not
	// have until they are drawn into it: it is laid over the frame's, so
	// the box sees the same scaled as at rest.
	type layerPart struct {
		tex *sdl.Texture
		src sdl.FRect
	}
	var kept [4]layerPart // as deep as layers go
	parts := kept[:0]     // innermost first
	for i := len(m.scales) - 1; i >= 0; i-- {
		l := m.scales[i]
		parts = append(parts, layerPart{l.tex, sdl.FRect{X: src.X - float32(l.x0), Y: src.Y - float32(l.y0), W: src.W, H: src.H}})
		src = sdl.FRect{X: l.x + (src.X-l.x)*l.kx, Y: l.y + (src.Y-l.y)*l.ky, W: src.W * l.kx, H: src.H * l.ky}
	}
	if !setRenderTarget(renderer, backdrop) {
		return false
	}
	renderTextureFlipped(renderer, s.frame, &src, sdl.FRect{W: float32(box.W), H: float32(box.H)})
	for i := len(parts) - 1; i >= 0; i-- {
		copyFlipped(renderer, parts[i].tex, parts[i].src, float32(box.W), float32(box.H))
	}
	setRenderTarget(renderer, target)
	return true
}

// copyFlipped draws src of tex, as much of it as is in tex, over the
// render target, which is w by h and takes all of src, bottom up.
func copyFlipped(renderer *sdl.Renderer, tex *sdl.Texture, src sdl.FRect, w, h float32) {
	var tw, th float32
	if tex == nil || src.W <= 0 || src.H <= 0 || !sdl.GetTextureSize(tex, &tw, &th) {
		return
	}
	x0, y0 := max(src.X, 0), max(src.Y, 0)
	x1, y1 := min(src.X+src.W, tw), min(src.Y+src.H, th)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	sx, sy := w/src.W, h/src.H
	part := sdl.FRect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	dst := sdl.FRect{X: (x0 - src.X) * sx, W: part.W * sx, H: part.H * sy}
	dst.Y = h - (y0-src.Y)*sy - dst.H
	renderTextureFlipped(renderer, tex, &part, dst)
}

// blankTexture is a white pixel, drawn stretched under a shader that
// samples nothing, which is then drawn as any texture is, batched.
func (s *shaderService) blankTexture(renderer *sdl.Renderer) *sdl.Texture {
	if s.blank != nil {
		return s.blank
	}
	tex := sdl.CreateTexture(renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessStatic, 1, 1)
	if tex == nil {
		return nil
	}
	white := [4]uint8{255, 255, 255, 255}
	sdl.UpdateTexture(tex, nil, unsafe.Pointer(&white[0]), 4)
	setTextureBlendMode(tex, sdl.BlendModeBlend)
	s.blank = tex
	return tex
}

// blendModeCut multiplies what is there by the alpha of what is drawn.
var blendModeCut = sync.OnceValue(func() sdl.BlendMode {
	return sdlComposeCustomBlendMode(
		sdl.BlendFactorZero, sdl.BlendFactorSrcAlpha, sdl.BlendOperationAdd,
		sdl.BlendFactorZero, sdl.BlendFactorSrcAlpha, sdl.BlendOperationAdd)
})

// cutToShape draws cut, a shader drawn into a texture box's size, at box
// in target, with what lies outside shape taken away. Drawn over a clear
// texture, the shader is there premultiplied by its alpha; the shape's
// mask then multiplies all four channels by its coverage.
func (a *App) cutToShape(renderer *sdl.Renderer, cut, target *sdl.Texture, box sdl.Rect, shape boxShape) {
	defer setTextureBlendMode(cut, sdl.BlendModeBlend) // a backdrop again next time
	m, ok := a.shapeMask(renderer, maskSpec{shape: shape, w: box.W, h: box.H})
	if ok {
		if !setTextureBlendMode(m.texture, blendModeCut()) {
			ok = false
		} else {
			a.drawMask(renderer, maskSpec{shape: shape, w: box.W, h: box.H}, 0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			setTextureBlendMode(m.texture, sdl.BlendModeBlend)
		}
	}
	setRenderTarget(renderer, target)
	if !ok {
		return // drawn uncut, the shader would cover what the shape leaves out
	}
	setTextureBlendMode(cut, sdl.BlendModeBlendPremultiplied)
	setTextureAlphaMod(cut, 255)
	dst := sdl.FRect{X: float32(box.X), Y: float32(box.Y), W: float32(box.W), H: float32(box.H)}
	renderTexture(renderer, cut, nil, &dst)
}

// backdrop is a texture w by h for a box's backdrop.
func (s *shaderService) backdrop(renderer *sdl.Renderer, w, h int32) *sdl.Texture {
	// A size used more than once in a frame takes a texture of its own, each
	// being drawn from only once the frame is sent; reuse any slot of the
	// same size from an earlier frame before allocating another.
	size := [2]int32{w, h}
	for ; ; size[0] += 1 << 16 {
		b, ok := s.backdrops[size]
		if !ok {
			break
		}
		if b.used != s.count {
			b.used = s.count
			return b.texture
		}
	}
	tex := sdl.CreateTexture(renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessTarget, w, h)
	if tex == nil {
		return nil
	}
	setTextureBlendMode(tex, sdl.BlendModeBlend)
	sdl.SetTextureScaleMode(tex, sdl.ScaleModeLinear)
	if s.backdrops == nil {
		s.backdrops = map[[2]int32]*shaderBackdrop{}
	}
	s.backdrops[size] = &shaderBackdrop{texture: tex, used: s.count}
	return tex
}

// requestThemeShaders reports whether the theme has shaders, and where
// the renderer runs them starts compiling those not compiled, so they are
// ready by the time they are first drawn.
func (a *App) requestThemeShaders() bool {
	found := false
	available := false
	checkedAvailable := false
	for e := range config.ElementCount {
		if path := a.style(e).Shader.V; path != "" {
			if !found {
				found = true
			}
			if !checkedAvailable {
				available = a.shadersAvailable()
				checkedAvailable = true
			}
			if available {
				a.requestShader(shaderKey{path, e == config.ElementPageSelection})
			}
		}
	}
	return found
}

// shaderProgram is the shader for key, or nil while it compiles
// or when it failed. One that fails is reported once and left out until
// the config changes.
func (a *App) shaderProgram(key shaderKey) *shaderProgram {
	if program, ok := a.shaders.programs[key]; ok {
		return program
	}
	a.requestShader(key)
	return nil
}

// requestShader starts compiling the shader for key, unless it
// is compiled or compiling.
func (a *App) requestShader(key shaderKey) {
	s := &a.shaders
	if _, ok := s.programs[key]; ok || s.compiling[key] {
		return
	}
	format, sdlFormat, err := a.shaderFormat()
	if err != nil {
		a.setShaderProgram(key, nil, err)
		return
	}
	file := key.path
	if !filepath.IsAbs(file) && a.config.ConfigPath != "" {
		file = filepath.Join(filepath.Dir(a.config.ConfigPath), file)
	}
	if s.compiling == nil {
		s.compiling = map[shaderKey]bool{}
	}
	s.compiling[key] = true
	gen, waker := s.gen, a.waker
	go func() {
		c := shaderCompiled{gen: gen, key: key, format: sdlFormat}
		source, err := os.ReadFile(file)
		if err == nil {
			c.program, err = shader.Compile(string(source), key.joined, format)
		}
		c.err = err
		s.mu.Lock()
		s.done = append(s.done, c)
		s.mu.Unlock()
		waker.wake()
	}()
}

// pollShaderCompiles takes the shaders compiled since it last looked,
// making them programs for the renderer.
func (a *App) pollShaderCompiles() {
	s := &a.shaders
	s.mu.Lock()
	done := s.done
	s.done = nil
	s.mu.Unlock()
	for _, c := range done {
		if c.gen != s.gen {
			continue // compiled for a config since replaced
		}
		delete(s.compiling, c.key)
		var program *shaderProgram
		err := c.err
		if err == nil {
			program, err = a.loadShaderProgram(c)
		}
		a.setShaderProgram(c.key, program, err)
		a.pendingRedraw = true
	}
}

func (a *App) setShaderProgram(key shaderKey, program *shaderProgram, err error) {
	s := &a.shaders
	if s.programs == nil {
		s.programs = map[shaderKey]*shaderProgram{}
	}
	s.programs[key] = program
	if err != nil {
		a.reportThemeError("shader "+key.path, "theme shader "+filepath.Base(key.path), err)
	}
}

// shaderFormat is the form the renderer's GPU takes shaders in.
func (a *App) shaderFormat() (shader.Format, sdl.GPUShaderFormat, error) {
	device := sdl.GetGPURendererDevice(a.renderer)
	if device == nil {
		return 0, 0, fmt.Errorf("the renderer has no GPU device")
	}
	switch formats := sdl.GetGPUShaderFormats(device); {
	case formats&sdl.GPUShaderFormatSPIRV != 0:
		return shader.FormatSPIRV, sdl.GPUShaderFormatSPIRV, nil
	case formats&sdl.GPUShaderFormatMSL != 0:
		return shader.FormatMSL, sdl.GPUShaderFormatMSL, nil
	case formats&sdl.GPUShaderFormatDXIL != 0:
		return shader.FormatDXIL, sdl.GPUShaderFormatDXIL, nil
	}
	return 0, 0, fmt.Errorf("the %s GPU driver takes shaders in no form onon translates to", sdl.GetGPUDeviceDriver(device))
}

// loadShaderProgram gives the GPU a compiled shader.
func (a *App) loadShaderProgram(c shaderCompiled) (*shaderProgram, error) {
	device := sdl.GetGPURendererDevice(a.renderer)
	if device == nil {
		return nil, fmt.Errorf("the renderer has no GPU device")
	}
	if len(c.program.Code) == 0 {
		return nil, fmt.Errorf("no shader")
	}
	info := sdl.GPUShaderCreateInfo{Stage: sdl.GPUShaderStageFragment, NumSamplers: 1, NumUniformBuffers: 1, Format: c.format}
	info.SetEntryPoint(c.program.Entry)
	info.Code, info.CodeSize = &c.program.Code[0], uint64(len(c.program.Code))
	compiled := sdl.CreateGPUShader(device, &info)
	if compiled == nil {
		return nil, fmt.Errorf("%s", sdl.GetError())
	}
	program := &shaderProgram{shader: compiled, usage: c.program.Usage}
	// The first state is made now, so a shader SDL refuses is reported.
	if program.state(a.renderer, 0) == nil {
		err := fmt.Errorf("%s", sdl.GetError())
		sdl.ReleaseGPUShader(device, compiled)
		return nil, err
	}
	return program, nil
}

// reset forgets the shaders compiled, so their files are read again.
func (s *shaderService) reset(renderer *sdl.Renderer) {
	for _, program := range s.programs {
		if program == nil {
			continue
		}
		for _, state := range program.states {
			sdlDestroyGPURenderState(state)
		}
		if device := sdl.GetGPURendererDevice(renderer); device != nil {
			sdl.ReleaseGPUShader(device, program.shader)
		}
	}
	s.programs, s.compiling = nil, nil
	s.gen++
	s.mu.Lock()
	s.done = nil
	s.mu.Unlock()
	s.noted = false
}

// releaseTextures frees the frame's texture, the backdrops and the blank.
func (s *shaderService) releaseTextures() {
	if s.frame != nil {
		sdl.DestroyTexture(s.frame)
		s.frame = nil
	}
	if s.blank != nil {
		sdl.DestroyTexture(s.blank)
		s.blank = nil
	}
	for size, b := range s.backdrops {
		sdl.DestroyTexture(b.texture)
		delete(s.backdrops, size)
	}
	s.needed = false
}
