package viewer

import (
	"unsafe"

	"onon/internal/platform"

	"github.com/ebitengine/purego"
	"github.com/jupiterrider/purego-sdl3/sdl"
)

// The SDL functions called for every event and everything drawn. The binding's
// own allocate on each call: the list of arguments, what they point to and
// what comes back. These pass SDL the same through memory kept for it, which
// is safe as SDL is only called from the main thread, and copies what it is
// given before it returns.

var (
	sdlPollEvent              = sdlFunction("SDL_PollEvent")
	sdlWaitEventTimeout       = sdlFunction("SDL_WaitEventTimeout")
	sdlRenderTexture          = sdlFunction("SDL_RenderTexture")
	sdlRenderFillRect         = sdlFunction("SDL_RenderFillRect")
	sdlRenderGeometry         = sdlFunction("SDL_RenderGeometry")
	sdlRenderClear            = sdlFunction("SDL_RenderClear")
	sdlRenderPresent          = sdlFunction("SDL_RenderPresent")
	sdlSetRenderTarget        = sdlFunction("SDL_SetRenderTarget")
	sdlGetRenderTarget        = sdlFunction("SDL_GetRenderTarget")
	sdlSetRenderDrawColor     = sdlFunction("SDL_SetRenderDrawColor")
	sdlSetRenderDrawBlendMode = sdlFunction("SDL_SetRenderDrawBlendMode")
	sdlSetRenderClipRect      = sdlFunction("SDL_SetRenderClipRect")
	sdlSetRenderViewport      = sdlFunction("SDL_SetRenderViewport")
	sdlGetRenderViewport      = sdlFunction("SDL_GetRenderViewport")
	sdlGetRenderOutputSize    = sdlFunction("SDL_GetRenderOutputSize")
	sdlSetTextureBlendMode    = sdlFunction("SDL_SetTextureBlendMode")
	sdlSetTextureColorMod     = sdlFunction("SDL_SetTextureColorMod")
	sdlSetTextureAlphaMod     = sdlFunction("SDL_SetTextureAlphaMod")
	sdlSetTextureScaleMode    = sdlFunction("SDL_SetTextureScaleMode")
	sdlCreateTexture          = sdlFunction("SDL_CreateTexture")
	sdlUpdateTexture          = sdlFunction("SDL_UpdateTexture")
	sdlDestroyTexture         = sdlFunction("SDL_DestroyTexture")
	sdlGetWindowFlags         = sdlFunction("SDL_GetWindowFlags")
	sdlGetWindowSize          = sdlFunction("SDL_GetWindowSize")
	sdlGetWindowSizeInPixels  = sdlFunction("SDL_GetWindowSizeInPixels")
	sdlTextInputActive        = sdlFunction("SDL_TextInputActive")
)

// sdlFunction is the address of an SDL function. The binding has loaded SDL
// by the time it is called, or stopped onon where there is none.
func sdlFunction(name string) uintptr {
	address, err := platform.SDLSymbol(name)
	if err != nil {
		panic(name + ": " + err.Error())
	}
	return address
}

// sdlMemory is what SDL is pointed to in a call.
var sdlMemory struct {
	args     [6]uintptr
	src, dst sdl.FRect
	rect     sdl.Rect
	size     [2]int32
	corners  [3]sdl.FPoint
	uniforms [4 << 10]byte
	vertices []sdl.Vertex
	indices  []int32
	pixels   []byte
}

func callSDL(function uintptr, args ...uintptr) uintptr {
	n := copy(sdlMemory.args[:], args)
	ret, _, _ := purego.SyscallN(function, sdlMemory.args[:n]...)
	return ret
}

// sdlTrue is whether an SDL function returned true, which only sets the
// low byte of what it returns.
func sdlTrue(ret uintptr) bool { return byte(ret) != 0 }

func handle[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }

// keepRect copies rect, unless it is nil, to where SDL is pointed to it.
func keepRect[T any](kept, rect *T) uintptr {
	if rect == nil {
		return 0
	}
	*kept = *rect
	return handle(kept)
}

// pollEvent takes the next event, if there is one.
func pollEvent(event *sdl.Event) bool {
	return sdlTrue(callSDL(sdlPollEvent, handle(event)))
}

// waitEvent waits for the next event for up to ms milliseconds, or for as
// long as it takes when that is below zero.
func waitEvent(event *sdl.Event, ms int) bool {
	return sdlTrue(callSDL(sdlWaitEventTimeout, handle(event), uintptr(ms)))
}

func renderTexture(renderer *sdl.Renderer, texture *sdl.Texture, src, dst *sdl.FRect) bool {
	m := &sdlMemory
	return sdlTrue(callSDL(sdlRenderTexture, handle(renderer), handle(texture), keepRect(&m.src, src), keepRect(&m.dst, dst)))
}

func renderFillRect(renderer *sdl.Renderer, rect *sdl.FRect) bool {
	return sdlTrue(callSDL(sdlRenderFillRect, handle(renderer), keepRect(&sdlMemory.dst, rect)))
}

func renderGeometry(renderer *sdl.Renderer, texture *sdl.Texture, vertices []sdl.Vertex, indices []int32) bool {
	if len(vertices) == 0 {
		return true
	}
	m := &sdlMemory
	m.vertices = append(m.vertices[:0], vertices...)
	m.indices = append(m.indices[:0], indices...)
	return sdlTrue(callSDL(sdlRenderGeometry, handle(renderer), handle(texture),
		handle(unsafe.SliceData(m.vertices)), uintptr(len(vertices)), handle(unsafe.SliceData(m.indices)), uintptr(len(indices))))
}

func renderClear(renderer *sdl.Renderer) bool {
	return sdlTrue(callSDL(sdlRenderClear, handle(renderer)))
}

func renderPresent(renderer *sdl.Renderer) bool {
	return sdlTrue(callSDL(sdlRenderPresent, handle(renderer)))
}

func setRenderTarget(renderer *sdl.Renderer, texture *sdl.Texture) bool {
	return sdlTrue(callSDL(sdlSetRenderTarget, handle(renderer), handle(texture)))
}

func getRenderTarget(renderer *sdl.Renderer) *sdl.Texture {
	ret := callSDL(sdlGetRenderTarget, handle(renderer))
	return *(**sdl.Texture)(unsafe.Pointer(&ret))
}

func setRenderDrawColor(renderer *sdl.Renderer, r, g, b, a uint8) bool {
	return sdlTrue(callSDL(sdlSetRenderDrawColor, handle(renderer), uintptr(r), uintptr(g), uintptr(b), uintptr(a)))
}

func setRenderDrawBlendMode(renderer *sdl.Renderer, mode sdl.BlendMode) bool {
	return sdlTrue(callSDL(sdlSetRenderDrawBlendMode, handle(renderer), uintptr(mode)))
}

func setRenderClipRect(renderer *sdl.Renderer, rect *sdl.Rect) bool {
	return sdlTrue(callSDL(sdlSetRenderClipRect, handle(renderer), keepRect(&sdlMemory.rect, rect)))
}

func setRenderViewport(renderer *sdl.Renderer, rect *sdl.Rect) bool {
	return sdlTrue(callSDL(sdlSetRenderViewport, handle(renderer), keepRect(&sdlMemory.rect, rect)))
}

func getRenderViewport(renderer *sdl.Renderer) sdl.Rect {
	sdlMemory.rect = sdl.Rect{}
	callSDL(sdlGetRenderViewport, handle(renderer), handle(&sdlMemory.rect))
	return sdlMemory.rect
}

func getRenderOutputSize(renderer *sdl.Renderer) (w, h int32, ok bool) {
	size := &sdlMemory.size
	ok = sdlTrue(callSDL(sdlGetRenderOutputSize, handle(renderer), handle(&size[0]), handle(&size[1])))
	return size[0], size[1], ok
}

func setTextureBlendMode(texture *sdl.Texture, mode sdl.BlendMode) bool {
	return sdlTrue(callSDL(sdlSetTextureBlendMode, handle(texture), uintptr(mode)))
}

func setTextureColorMod(texture *sdl.Texture, r, g, b uint8) bool {
	return sdlTrue(callSDL(sdlSetTextureColorMod, handle(texture), uintptr(r), uintptr(g), uintptr(b)))
}

func setTextureAlphaMod(texture *sdl.Texture, alpha uint8) bool {
	return sdlTrue(callSDL(sdlSetTextureAlphaMod, handle(texture), uintptr(alpha)))
}

func setTextureScaleMode(texture *sdl.Texture, mode sdl.ScaleMode) bool {
	return sdlTrue(callSDL(sdlSetTextureScaleMode, handle(texture), uintptr(mode)))
}

func createTexture(renderer *sdl.Renderer, format sdl.PixelFormat, access sdl.TextureAccess, w, h int32) *sdl.Texture {
	ret := callSDL(sdlCreateTexture, handle(renderer), uintptr(format), uintptr(access), uintptr(w), uintptr(h))
	return *(**sdl.Texture)(unsafe.Pointer(&ret))
}

// updateTexture fills rect of texture, or all of it if it is nil, with pixels,
// whose rows are pitch bytes apart.
func updateTexture(texture *sdl.Texture, rect *sdl.Rect, pixels []byte, pitch int) bool {
	m := &sdlMemory
	m.pixels = pixels // which keeps them off the stack, where they could move
	ok := sdlTrue(callSDL(sdlUpdateTexture, handle(texture), keepRect(&m.rect, rect), handle(unsafe.SliceData(pixels)), uintptr(pitch)))
	m.pixels = nil
	return ok
}

func destroyTexture(texture *sdl.Texture) {
	if texture != nil {
		callSDL(sdlDestroyTexture, handle(texture))
	}
}

func getWindowFlags(window *sdl.Window) sdl.WindowFlags {
	return sdl.WindowFlags(callSDL(sdlGetWindowFlags, handle(window)))
}

// windowPixelDensity is how many pixels there are to one of the window's
// points, as SDL_GetWindowPixelDensity works it out.
func windowPixelDensity(window *sdl.Window) float32 {
	size := &sdlMemory.size
	if !sdlTrue(callSDL(sdlGetWindowSize, handle(window), handle(&size[0]), handle(&size[1]))) || size[0] <= 0 {
		return 1
	}
	points := size[0]
	if !sdlTrue(callSDL(sdlGetWindowSizeInPixels, handle(window), handle(&size[0]), handle(&size[1]))) {
		return 1
	}
	return float32(size[0]) / float32(points)
}

func textInputActive(window *sdl.Window) bool {
	return sdlTrue(callSDL(sdlTextInputActive, handle(window)))
}

// The shader functions, whose addresses renderStateSymbols loads, as an SDL
// that runs no shaders lacks them.
var sdlSetGPURenderState, sdlSetGPURenderStateFragmentUniforms, sdlRenderTextureAffine uintptr

func setGPURenderState(renderer *sdl.Renderer, state unsafe.Pointer) bool {
	return sdlTrue(callSDL(sdlSetGPURenderState, handle(renderer), uintptr(state)))
}

// setShaderUniforms gives state's shader its uniforms.
func setShaderUniforms(state unsafe.Pointer, uniforms []byte) bool {
	n := copy(sdlMemory.uniforms[:], uniforms)
	return sdlTrue(callSDL(sdlSetGPURenderStateFragmentUniforms, uintptr(state), 0, handle(&sdlMemory.uniforms[0]), uintptr(n)))
}

// renderTextureFlipped draws src of texture in dst upside down.
func renderTextureFlipped(renderer *sdl.Renderer, texture *sdl.Texture, src *sdl.FRect, dst sdl.FRect) bool {
	m := &sdlMemory
	left, right, top, bottom := dst.X, dst.X+dst.W, dst.Y, dst.Y+dst.H
	// Where the texture's top left, top right and bottom left go.
	m.corners = [3]sdl.FPoint{{X: left, Y: bottom}, {X: right, Y: bottom}, {X: left, Y: top}}
	return sdlTrue(callSDL(sdlRenderTextureAffine, handle(renderer), handle(texture), keepRect(&m.src, src),
		handle(&m.corners[0]), handle(&m.corners[1]), handle(&m.corners[2])))
}
