package viewer

import (
	"fmt"
	"image"
	"maps"
	"runtime"
	"sync"
	"sync/atomic"

	"onon/internal/config"
	"onon/internal/mupdf"
)

type renderRequest struct {
	generation int
	key        tileKey
	scale      float64         // render scale; a tile's key.scale, or a thumbnail's
	rect       image.Rectangle // device pixels to render at scale
	version    tileVersion     // the content a thumbnail render shows
	altColors  bool
	aaLevel    int
	priority   int
	links      bool // report the page's links and annotations, which the viewer lacks

	// Colors the render is remapped to when altColors is set, leaving
	// raster images alone when keepImages is.
	altBackground, altForeground [3]uint8
	keepImages                   bool
}

type renderUpdate struct {
	request  renderRequest
	rendered *mupdf.RenderedPage
	links    []mupdf.Link // when request.links
	annots   []mupdf.Annotation
	err      error
}

// renderWorker rasterises tiles on a pool of goroutines, each with its own
// MuPDF renderer, taking the most urgent wanted request from a shared queue.
type renderWorker struct {
	workerLifecycle
	doc        *mupdf.Document
	slots      []*renderSlot
	requests   chan renderRequest
	updates    chan renderUpdate
	generation atomic.Int32

	mu              sync.Mutex
	queue           []renderRequest
	wanted, visible tileSet // nil until they are set

	imageMu     sync.Mutex
	imageBounds map[int][]mupdf.Rect
}

type renderSlot struct {
	renderer *mupdf.Renderer

	mu        sync.Mutex
	key       tileKey // of the tile being rendered
	rendering bool
}

func (s *renderSlot) active() (tileKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.key, s.rendering
}

func (s *renderSlot) setActive(key tileKey, rendering bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key, s.rendering = key, rendering
}

// tileSet is a set of tiles. The view's change as it scrolls, so they are
// emptied and filled again rather than made anew, and the worker has copies.
type tileSet map[tileKey]bool

// emptied is s with nothing in it, made if there is none.
func (s tileSet) emptied() tileSet {
	if s == nil {
		return tileSet{}
	}
	clear(s)
	return s
}

func (s *renderSlot) cancel() {
	if s.renderer != nil {
		s.renderer.Cancel()
	}
}

func newRenderWorker(doc *mupdf.Document, threads int, wake func()) *renderWorker {
	w := &renderWorker{
		workerLifecycle: newWorkerLifecycle(wake),
		doc:             doc,
		requests:        make(chan renderRequest, 128),
		updates:         make(chan renderUpdate, maxPendingPrefetchRenders),
	}
	if err := w.startSlots(doc, threads); err != nil {
		go func() {
			sendWorkerUpdate(&w.workerLifecycle, w.updates, renderUpdate{err: err})
			w.closeOnce.Do(func() { close(w.closing) })
			close(w.done)
		}()
		return w
	}
	var wg sync.WaitGroup
	for _, slot := range w.slots {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.run(slot)
		}()
	}
	go func() {
		wg.Wait()
		w.discardUpdates()
		close(w.done)
	}()
	return w
}

// discardUpdates frees the tiles of updates left uncollected once the
// workers have stopped.
func (w *renderWorker) discardUpdates() {
	for {
		select {
		case update := <-w.updates:
			update.rendered.Close()
		default:
			return
		}
	}
}

func (w *renderWorker) startSlots(doc *mupdf.Document, threads int) error {
	if doc == nil {
		return fmt.Errorf("render worker: no document open")
	}
	for range max(1, threads) {
		renderer, err := doc.NewRenderer()
		if err != nil {
			for _, slot := range w.slots {
				slot.renderer.Close()
			}
			w.slots = nil
			return err
		}
		w.slots = append(w.slots, &renderSlot{renderer: renderer})
	}
	return nil
}

func (w *renderWorker) Close() {
	w.Cancel()
	w.workerLifecycle.Close()
}

func (w *renderWorker) Cancel() {
	if w == nil {
		return
	}
	for _, slot := range w.slots {
		slot.cancel()
	}
}

func (w *renderWorker) SetGeneration(generation int) {
	w.generation.Store(int32(generation))
	w.Cancel()
}

// SetWanted replaces the set of tiles worth rendering and cancels a render
// in progress that is no longer among them.
func (w *renderWorker) SetWanted(keys tileSet) {
	w.mu.Lock()
	w.wanted = w.wanted.emptied()
	maps.Copy(w.wanted, keys)
	w.mu.Unlock()
	for _, slot := range w.slots {
		if key, ok := slot.active(); ok && !keys[key] {
			slot.cancel()
		}
	}
}

// SetVisible replaces the set of on-screen tiles, which render first.
func (w *renderWorker) SetVisible(keys tileSet) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.visible = w.visible.emptied()
	maps.Copy(w.visible, keys)
}

// CancelNotVisible cancels renders of tiles outside visible and returns them.
func (w *renderWorker) CancelNotVisible(visible tileSet) []tileKey {
	var cancelled []tileKey
	for _, slot := range w.slots {
		if key, ok := slot.active(); ok && !visible[key] {
			slot.cancel()
			cancelled = append(cancelled, key)
		}
	}
	return cancelled
}

func (w *renderWorker) Enqueue(req renderRequest) bool {
	select {
	case <-w.closing:
		return false
	case w.requests <- req:
		return true
	default:
		return false
	}
}

// DrainUnwanted drops queued requests that are stale or no longer wanted.
func (w *renderWorker) DrainUnwanted(gen int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drainRequestsLocked()
	queue := w.queue[:0]
	for _, req := range w.queue {
		if w.requestWanted(req, gen) {
			queue = append(queue, req)
		}
	}
	w.queue = queue
}

func (w *renderWorker) drainRequestsLocked() {
	for {
		select {
		case req := <-w.requests:
			w.queue = append(w.queue, req)
		default:
			return
		}
	}
}

func (w *renderWorker) requestWanted(req renderRequest, gen int) bool {
	if req.generation != gen {
		return false
	}
	return w.wanted == nil || w.wanted[req.key]
}

func (w *renderWorker) run(slot *renderSlot) {
	defer slot.renderer.Close()
	for {
		req, ok := w.next()
		if !ok {
			return
		}
		slot.renderer.Arm()
		slot.setActive(req.key, true)
		rendered, err := slot.renderer.Render(req.key.page, req.scale, req.rect, req.aaLevel)
		if err == nil && req.altColors {
			remapPageColors(rendered.Image, req.altBackground, req.altForeground, w.keptImageRects(req, rendered))
		}
		slot.setActive(req.key, false)
		var links []mupdf.Link
		var annots []mupdf.Annotation
		if err == nil && req.links {
			links, _ = w.doc.Links(req.key.page) // a page without links is as good as one whose links fail to load
			annots, _ = w.doc.Annotations(req.key.page)
		}
		if !sendWorkerUpdate(&w.workerLifecycle, w.updates, renderUpdate{request: req, rendered: rendered, links: links, annots: annots, err: err}) {
			rendered.Close()
		}
	}
}

// next blocks until a wanted request is queued, or reports false once the
// worker is closing.
func (w *renderWorker) next() (renderRequest, bool) {
	for {
		w.mu.Lock()
		w.drainRequestsLocked()
		req, queue, ok := w.popNextRequest(w.queue)
		w.queue = queue
		w.mu.Unlock()
		if ok {
			return req, true
		}
		select {
		case <-w.closing:
			return renderRequest{}, false
		case req := <-w.requests:
			w.mu.Lock()
			w.queue = append(w.queue, req)
			w.mu.Unlock()
		}
	}
}

// keptImageRects returns the image areas a recolour should skip, in the
// rendered tile's pixel coordinates.
func (w *renderWorker) keptImageRects(req renderRequest, rendered *mupdf.RenderedPage) []image.Rectangle {
	if !req.keepImages || w.doc == nil {
		return nil
	}
	w.imageMu.Lock()
	images, cached := w.imageBounds[req.key.page]
	w.imageMu.Unlock()
	if !cached {
		var err error
		images, err = w.doc.ImageBounds(req.key.page)
		if err != nil {
			return nil
		}
		w.imageMu.Lock()
		if w.imageBounds == nil {
			w.imageBounds = map[int][]mupdf.Rect{}
		}
		w.imageBounds[req.key.page] = images
		w.imageMu.Unlock()
	}
	origin := image.Pt(rendered.X, rendered.Y)
	rects := make([]image.Rectangle, len(images))
	for i, bounds := range images {
		rects[i] = mupdf.DeviceRect(bounds, req.scale).Sub(origin)
	}
	return rects
}

func (w *renderWorker) popNextRequest(queue []renderRequest) (renderRequest, []renderRequest, bool) {
	gen := int(w.generation.Load())
	priority := func(req renderRequest) int {
		if w.visible == nil {
			return req.priority
		}
		if w.visible[req.key] {
			return 0
		}
		if req.priority <= 0 {
			return renderPrefetchPriority
		}
		return req.priority
	}
	best := -1
	bestPrio := 0
	for i, req := range queue {
		if !w.requestWanted(req, gen) {
			continue
		}
		p := priority(req)
		if best < 0 || p < bestPrio {
			best = i
			bestPrio = p
		}
	}
	if best < 0 {
		return renderRequest{}, queue[:0], false
	}
	req := queue[best]
	copy(queue[best:], queue[best+1:])
	queue = queue[:len(queue)-1]
	return req, queue, true
}

// renderThreadCount leaves a core for the UI when render_threads is 0 (auto).
func renderThreadCount(cfg config.Config) int {
	if cfg.RenderThreads > 0 {
		return cfg.RenderThreads
	}
	return min(4, max(1, runtime.NumCPU()-1))
}
