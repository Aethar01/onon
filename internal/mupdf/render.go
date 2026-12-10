package mupdf

/*
#include <stdlib.h>
#include "mupdf_bridge.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"unsafe"
)

// ErrCancelled reports a render stopped by Cancel; its partial output is
// discarded.
var ErrCancelled = errors.New("render cancelled")

// Renderer rasterises pages on a private MuPDF context. The document lock is
// held only while fetching a page's display list, so renderers run
// concurrently with each other and with other document calls.
//
// Arm, Render and Close must be called from one goroutine at a time; Cancel
// may be called from any goroutine.
type Renderer struct {
	doc    *Document
	mu     sync.Mutex // guards handle against Cancel racing Close
	handle *C.onon_renderer
}

func (d *Document) NewRenderer() (*Renderer, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureOpenLocked(); err != nil {
		return nil, err
	}
	return d.newRendererLocked()
}

func (d *Document) newRendererLocked() (*Renderer, error) {
	var cerr *C.char
	handle := C.onon_new_renderer(d.handle, &cerr)
	if handle == nil {
		return nil, consumeError("new renderer", cerr)
	}
	return &Renderer{doc: d, handle: handle}, nil
}

func (r *Renderer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	C.onon_drop_renderer(r.handle)
	r.handle = nil
}

// Arm clears a previous Cancel, so that the next Render runs unless
// cancelled after this. Call it before making that render cancellable.
func (r *Renderer) Arm() {
	r.mu.Lock()
	defer r.mu.Unlock()
	C.onon_arm_renderer(r.handle)
}

// Cancel aborts the render in progress, or the next one if the renderer is
// armed and has not started it yet.
func (r *Renderer) Cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	C.onon_cancel_renderer(r.handle)
}

const (
	maxPooledTileBuffers = 4
	maxPooledTileBytes   = 4 << 20 // standard 1024x1024 RGBA tile
)

type pooledTileBuf struct {
	ptr unsafe.Pointer
	cap int
}

var tileBufPool struct {
	mu   sync.Mutex
	bufs []pooledTileBuf
}

func acquireTileBuf(hintBytes int) pooledTileBuf {
	tileBufPool.mu.Lock()
	defer tileBufPool.mu.Unlock()
	best := -1
	for i, b := range tileBufPool.bufs {
		if b.cap >= hintBytes {
			if best < 0 || b.cap < tileBufPool.bufs[best].cap {
				best = i
			}
		}
	}
	if best < 0 {
		return pooledTileBuf{}
	}
	b := tileBufPool.bufs[best]
	last := len(tileBufPool.bufs) - 1
	tileBufPool.bufs[best] = tileBufPool.bufs[last]
	tileBufPool.bufs = tileBufPool.bufs[:last]
	return b
}

func releaseTileBuf(ptr unsafe.Pointer, cap int) {
	if ptr == nil {
		return
	}
	if cap > 0 && cap <= maxPooledTileBytes {
		tileBufPool.mu.Lock()
		if len(tileBufPool.bufs) < maxPooledTileBuffers {
			tileBufPool.bufs = append(tileBufPool.bufs, pooledTileBuf{ptr: ptr, cap: cap})
			tileBufPool.mu.Unlock()
			return
		}
		tileBufPool.mu.Unlock()
	}
	C.onon_free_rendered_page((*C.uchar)(ptr))
}

// DrainTileBufferPool frees all pooled C tile pixel buffers immediately.
func DrainTileBufferPool() {
	tileBufPool.mu.Lock()
	bufs := tileBufPool.bufs
	tileBufPool.bufs = nil
	tileBufPool.mu.Unlock()
	for _, b := range bufs {
		C.onon_free_rendered_page((*C.uchar)(b.ptr))
	}
}

// Render rasterises the part of page inside clip, given in device pixels at
// scale. The result's X and Y give its origin in the same space.
func (r *Renderer) Render(page int, scale float64, clip image.Rectangle, aaLevel int) (*RenderedPage, error) {
	if r.handle == nil {
		return nil, fmt.Errorf("render page: renderer is closed")
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return nil, fmt.Errorf("render page: invalid scale %g", scale)
	}
	if aaLevel < 0 {
		return nil, fmt.Errorf("render page: invalid antialias level %d", aaLevel)
	}
	list, err := r.doc.displayList(page)
	if err != nil {
		return nil, err
	}
	var reuse pooledTileBuf
	if clip.Dx() > 0 && clip.Dy() > 0 {
		if hint := int64(clip.Dx()) * int64(clip.Dy()) * 4; hint > 0 && hint <= maxPooledTileBytes {
			reuse = acquireTileBuf(int(hint))
		}
	}
	var samples *C.uchar
	var outCap C.size_t
	var width, height, stride, x, y C.int
	var cerr *C.char
	switch C.onon_render_display_list(r.handle, list, C.float(scale), irect(clip), C.int(aaLevel), (*C.uchar)(reuse.ptr), C.size_t(reuse.cap), &samples, &outCap, &width, &height, &stride, &x, &y, &cerr) {
	case 0:
		return nil, consumeError("render page", cerr)
	case 2:
		return nil, ErrCancelled
	}
	if samples == nil {
		return &RenderedPage{Image: image.NewRGBA(image.Rect(0, 0, 0, 0)), X: int(x), Y: int(y)}, nil
	}
	img := &image.RGBA{Pix: unsafe.Slice((*byte)(unsafe.Pointer(samples)), int(stride)*int(height)), Stride: int(stride), Rect: image.Rect(0, 0, int(width), int(height))}
	return &RenderedPage{Image: img, X: int(x), Y: int(y), samples: unsafe.Pointer(samples), cap: int(outCap)}, nil
}

func irect(r image.Rectangle) C.onon_irect {
	return C.onon_irect{x0: C.int(r.Min.X), y0: C.int(r.Min.Y), x1: C.int(r.Max.X), y1: C.int(r.Max.Y)}
}

// DeviceRect is the pixel bounding box of a page at scale, rounded as
// MuPDF rounds it when rendering.
func DeviceRect(bounds Rect, scale float64) image.Rectangle {
	const epsilon = 0.001
	s := float32(scale)
	return image.Rect(
		int(math.Floor(float64(bounds.X0*s+epsilon))),
		int(math.Floor(float64(bounds.Y0*s+epsilon))),
		int(math.Ceil(float64(bounds.X1*s-epsilon))),
		int(math.Ceil(float64(bounds.Y1*s-epsilon))),
	)
}

// displayList returns a reference that onon_render_display_list consumes.
func (d *Document) displayList(page int) (*C.fz_display_list, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return nil, err
	}
	var list *C.fz_display_list
	var cerr *C.char
	if ok := C.onon_page_display_list(d.handle, C.int(page), &list, &cerr); ok == 0 {
		return nil, consumeError("render page", cerr)
	}
	return list, nil
}
