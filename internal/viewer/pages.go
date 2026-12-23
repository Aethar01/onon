package viewer

import (
	"image"
	"image/color"
	"math"
	"runtime/debug"
	"slices"
	"time"

	"onon/internal/config"
	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func (a *App) drawPages(renderer *sdl.Renderer) {
	a.loaderVisible = false
	if a.renderMode == renderSingle {
		a.drawSinglePage(renderer)
		return
	}
	a.drawContinuousPages(renderer)
}

func (a *App) drawContinuousPages(renderer *sdl.Renderer) {
	viewportW, viewportH := a.viewportSize()
	margin := a.renderMargin()
	minY := a.scrollY - margin
	maxY := a.scrollY + float64(viewportH) + margin
	shown := a.shownPages[:0]
	a.forEachContinuousPage(minY, maxY, func(page int, x, y, width, height float64) {
		if x+width < 0 || x > float64(viewportW) || y+height < 0 || y > float64(viewportH) {
			return
		}
		shown = append(shown, shownPage{page, x, y, width, height})
	})
	a.shownPages = shown
	a.drawShownPages(renderer, shown)
	a.drawSelection(renderer)
	a.drawOverviewSelection(renderer)
}

// shownPage is a page drawn this frame, and where.
type shownPage struct {
	page                int
	x, y, width, height float64
}

// drawShownPages draws the pages on screen, each knowing where the others
// are, for its shadow to fall beside them and not over them.
func (a *App) drawShownPages(renderer *sdl.Renderer, shown []shownPage) {
	a.pageBoxes = a.pageBoxes[:0]
	for _, p := range shown {
		a.pageBoxes = append(a.pageBoxes, pixelRect(sdl.FRect{X: float32(p.x), Y: float32(p.y), W: float32(p.width), H: float32(p.height)}))
	}
	for _, p := range shown {
		a.drawPage(renderer, p.page, p.x, p.y, p.width, p.height)
	}
	a.pageBoxes = a.pageBoxes[:0]
}

func (a *App) drawSinglePage(renderer *sdl.Renderer) {
	if len(a.rows) == 0 || a.page < 0 || a.page >= len(a.pageToRow) {
		return
	}
	viewportW, viewportH := a.viewportSize()
	row := a.rows[a.pageToRow[a.page]]
	shown := a.shownPages[:0]
	for i, page := range row.pages {
		x, y := a.rowPageScreenOrigin(row, i)
		if x+row.pageW[i] < 0 || x > float64(viewportW) || y+row.pageH[i] < 0 || y > float64(viewportH) {
			continue
		}
		shown = append(shown, shownPage{page, x, y, row.pageW[i], row.pageH[i]})
	}
	a.shownPages = shown
	a.drawShownPages(renderer, shown)
	a.drawSelection(renderer)
}

func (a *App) drawPage(renderer *sdl.Renderer, page int, x, y, width, height float64) {
	// A page turned by quarter turns is styled as the page element; the
	// style's box would not fit one turned otherwise.
	st, fill := a.style(config.ElementPage), &a.pageFill
	styled := math.Mod(normalizeRotation(a.rotation), 90) == 0
	box := sdl.FRect{X: float32(x), Y: float32(y), W: float32(width), H: float32(height)}
	if styled {
		*fill = *st
		fill.Shadow.V, fill.BorderWidth.V = config.Shadow{}, 0
		a.drawBox(renderer, fill, box)
		defer a.finishPageBox(renderer, st, box)
	} else {
		_ = a.drawPageBackground(renderer, x, y, page)
	}
	viewportW, viewportH := a.viewportSize()
	version := a.tileVersion(page)
	var tiles []*renderedTile
	if a.overview != nil {
		if thumb, ok := a.cache.get(thumbnailKey(page)); ok {
			tiles = append(a.pageTilesDrawn[:0], thumb)
		}
	} else {
		tiles = a.visiblePageTiles(page, version, x, y, viewportW, viewportH)
	}
	for _, tile := range tiles {
		a.drawTile(renderer, tile, x, y, viewportW, viewportH)
	}
	if len(tiles) == 0 && a.config.LoadingIndicator && a.pagePending(page) {
		a.drawInkLoader(renderer, x, y, width, height, time.Since(startTime))
		a.loaderVisible = true
	}
	a.drawFreshHighlights(renderer, page, x, y)
	a.drawNoteMarks(renderer, page, x, y)
	a.drawSearchHighlightsForPage(renderer, page, x, y)
	a.drawAnnotationOutline(renderer, page, x, y)
}

// visiblePageTiles returns the tiles to draw for page. When the target scale's
// current-version tiles cover the entire visible portion of the page, only
// those tiles are returned — skipping thumbnail and lower-resolution overdraw.
func (a *App) visiblePageTiles(page int, version tileVersion, x, y float64, viewportW, viewportH int) []*renderedTile {
	if page >= 0 && page < len(a.pageMetrics) {
		scale := a.renderScaleFor(a.scale)
		pageRect := mupdf.DeviceRect(a.pageMetrics[page].bounds, scale)
		viewport := sdl.FRect{W: float32(viewportW), H: float32(viewportH)}
		onScreen := a.pageDeviceArea(page, x, y, viewport, scale)
		needed := tilesCovering(a.coveringTiles[:0], pageRect, onScreen)
		a.coveringTiles = needed
		if len(needed) > 0 {
			allPresent := true
			covered := a.pageTilesDrawn[:0]
			for _, pt := range needed {
				tile, ok := a.cache.get(tileKey{page: page, scale: scale, x: pt.X, y: pt.Y, version: version})
				if !ok {
					allPresent = false
					break
				}
				covered = append(covered, tile)
			}
			a.pageTilesDrawn = covered
			if allPresent {
				return covered
			}
		}
	}
	a.pageTilesDrawn = a.cache.pageTiles(a.pageTilesDrawn[:0], page, version)
	return a.pageTilesDrawn
}

// finishPageBox draws what goes over a page: the canvas over the corners
// its shape leaves, then its shadow, cut away where the page is so it
// falls only beside it, and kept off the other pages on screen, as one
// under them all would be, then its border.
func (a *App) finishPageBox(renderer *sdl.Renderer, st *config.Style, rect sdl.FRect) {
	box := pixelRect(rect)
	if box.W <= 0 || box.H <= 0 {
		return
	}
	shape := a.boxShape(st, box)
	if shape.Kind != "rect" || shape.radius != [4]float32{} {
		a.drawMask(renderer, maskSpec{shape: shape, w: box.W, h: box.H, invert: true}, box.X, box.Y, a.backgroundColor())
	}
	layers := st.Shadow.V.List()
	for i := len(layers) - 1; i >= 0; i-- {
		layer := layers[i]
		clr := a.styleColor(layer.Color, st.Opacity.V)
		if clr.A == 0 {
			continue
		}
		dx, dy := int32(math.Round(float64(a.px(layer.X)))), int32(math.Round(float64(a.px(layer.Y))))
		spec := maskSpec{shape: shape, w: box.W, h: box.H, spread: a.px(layer.Spread), blur: a.px(layer.Blur), cut: true, cutX: float32(-dx), cutY: float32(-dy)}
		// As far as the shadow reaches, and a little, for the clips.
		reach := int32(math.Ceil(float64(a.px(math.Abs(layer.Spread))))) + blurMargin(spec.blur) + 2
		extent := sdl.Rect{X: box.X + dx - reach, Y: box.Y + dy - reach, W: box.W + 2*reach, H: box.H + 2*reach}
		beside, whole := a.shadowParts.split(extent, a.pageBoxes, box)
		if whole {
			a.drawMask(renderer, spec, box.X+dx, box.Y+dy, clr)
			continue
		}
		viewportW, viewportH := a.viewportSize()
		clipped := false
		for _, part := range beside {
			if part.X >= int32(viewportW) || part.Y >= int32(viewportH) || part.X+part.W <= 0 || part.Y+part.H <= 0 {
				continue
			}
			if clipped {
				a.clips = a.clips[:len(a.clips)-1] // replaced by the next, not taken away between
			}
			a.pushClip(renderer, sdl.FRect{X: float32(part.X), Y: float32(part.Y), W: float32(part.W), H: float32(part.H)})
			clipped = true
			a.drawMask(renderer, spec, box.X+dx, box.Y+dy, clr)
		}
		if clipped {
			a.popClip(renderer)
		}
	}
	a.drawDefaultBox(renderer, st, rect, boxBorder)
}

// outsideRects is what is left of a rect once others are cut out of it. It
// keeps the slices that takes, so that drawing need not allocate them.
type outsideRects struct{ parts, next []sdl.Rect }

// split is the parts of r outside every one of holes but own, and whether
// that is the whole of r, none of them reaching into it. The parts are good
// until it is called again.
func (o *outsideRects) split(r sdl.Rect, holes []sdl.Rect, own sdl.Rect) (parts []sdl.Rect, whole bool) {
	parts, whole = append(o.parts[:0], r), true
	next := o.next
	for _, hole := range holes {
		if hole == own {
			continue
		}
		next = next[:0]
		for _, p := range parts {
			cut := intersectRects(p, hole)
			if cut.W == 0 || cut.H == 0 {
				next = append(next, p)
				continue
			}
			whole = false
			// The strips above and below the hole, then those beside it.
			if cut.Y > p.Y {
				next = append(next, sdl.Rect{X: p.X, Y: p.Y, W: p.W, H: cut.Y - p.Y})
			}
			if bottom := p.Y + p.H; cut.Y+cut.H < bottom {
				next = append(next, sdl.Rect{X: p.X, Y: cut.Y + cut.H, W: p.W, H: bottom - cut.Y - cut.H})
			}
			if cut.X > p.X {
				next = append(next, sdl.Rect{X: p.X, Y: cut.Y, W: cut.X - p.X, H: cut.H})
			}
			if right := p.X + p.W; cut.X+cut.W < right {
				next = append(next, sdl.Rect{X: cut.X + cut.W, Y: cut.Y, W: right - cut.X - cut.W, H: cut.H})
			}
		}
		parts, next = next, parts
	}
	o.parts, o.next = parts, next
	return parts, whole
}

// drawTile draws a tile of the page whose screen origin is (x, y). The
// tile is rotated about its own centre, placed where that centre falls on
// the rotated page.
func (a *App) drawTile(renderer *sdl.Renderer, tile *renderedTile, x, y float64, viewportW, viewportH int) {
	dst, ok := a.tileRect(tile, x, y, viewportW, viewportH)
	if !ok {
		return
	}
	if normalizeRotation(a.rotation) == 0 {
		renderTexture(renderer, tile.texture, nil, &dst)
		return
	}
	a.rotatedRect = dst
	sdl.RenderTextureRotated(renderer, tile.texture, nil, &a.rotatedRect, a.rotation, nil, sdl.FlipNone)
}

// tileRect is where a tile of the page whose screen origin is (x, y) is
// drawn before it is rotated, and false if it is off screen.
func (a *App) tileRect(tile *renderedTile, x, y float64, viewportW, viewportH int) (sdl.FRect, bool) {
	return tileRectAt(tile, a.pageTransform(tile.key.page), a.scale, x, y, viewportW, viewportH)
}

// tileRectAt is tileRect for a page drawn by t at scale.
func tileRectAt(tile *renderedTile, t pageTransform, scale, x, y float64, viewportW, viewportH int) (sdl.FRect, bool) {
	drawScale := scale / tile.scale
	drawW := float64(tile.rect.Dx()) * drawScale
	drawH := float64(tile.rect.Dy()) * drawScale
	pageX := (float64(tile.rect.Min.X) + float64(tile.rect.Dx())/2) / tile.scale
	pageY := (float64(tile.rect.Min.Y) + float64(tile.rect.Dy())/2) / tile.scale
	dx, dy := t.toScreen(pageX, pageY)
	centerX, centerY := x+dx, y+dy
	if radius := math.Max(drawW, drawH) / 2; centerX+radius < 0 || centerY+radius < 0 || centerX-radius > float64(viewportW) || centerY-radius > float64(viewportH) {
		return sdl.FRect{}, false
	}
	return sdl.FRect{
		X: float32(centerX - drawW/2),
		Y: float32(centerY - drawH/2),
		W: float32(drawW),
		H: float32(drawH),
	}, true
}

func (a *App) drawPageBackground(renderer *sdl.Renderer, x, y float64, page int) error {
	clr := a.pageBackgroundColor()
	if normalizeRotation(a.rotation) == 0 {
		m := a.pageMetrics[page]
		return fillRect(renderer, sdl.FRect{X: float32(x), Y: float32(y), W: float32(m.width * a.scale), H: float32(m.height * a.scale)}, clr)
	}
	return renderBool(renderGeometry(renderer, nil, pageBackgroundVertices(x, y, a.pageMetrics[page].bounds, a.scale, a.rotation, clr), []int32{0, 1, 2, 1, 3, 2}), "render geometry")
}

func pageBackgroundVertices(x, y float64, bounds mupdf.Rect, scale, rotation float64, clr color.RGBA) []sdl.Vertex {
	t := newPageTransform(bounds, scale, rotation)
	points := []mupdf.Point{
		{X: float64(bounds.X0), Y: float64(bounds.Y0)},
		{X: float64(bounds.X1), Y: float64(bounds.Y0)},
		{X: float64(bounds.X0), Y: float64(bounds.Y1)},
		{X: float64(bounds.X1), Y: float64(bounds.Y1)},
	}
	vertices := make([]sdl.Vertex, len(points))
	color := sdl.FColor{R: float32(clr.R) / 255, G: float32(clr.G) / 255, B: float32(clr.B) / 255, A: float32(clr.A) / 255}
	for i, point := range points {
		dx, dy := t.toScreen(point.X, point.Y)
		vertices[i] = sdl.Vertex{
			Position: sdl.FPoint{X: float32(x + dx), Y: float32(y + dy)},
			Color:    color,
		}
	}
	return vertices
}

// tileCandidate is a tile that the current view wants rendered.
type tileCandidate struct {
	key      tileKey
	rect     image.Rectangle
	distance int // device pixels from the viewport; 0 when on screen
}

// prefetchVisiblePages requests the tiles covering the viewport, then the
// nearest tiles within the prefetch margin, and tells the render worker
// which tiles are still wanted.
func (a *App) prefetchVisiblePages() {
	if len(a.rows) == 0 {
		return
	}
	viewportW, viewportH := a.viewportSize()
	scale := a.renderScaleFor(a.scale)
	key := prefetchKey{
		generation:       a.generation,
		renderGeneration: a.renderGeneration,
		tileStyle:        a.tileStyle,
		pageRevSeq:       a.pageRevSeq,
		renderMode:       a.renderMode,
		page:             a.page,
		scale:            a.scale,
		renderScale:      scale,
		scrollX:          a.scrollX,
		scrollY:          a.scrollY,
		viewportW:        viewportW,
		viewportH:        viewportH,
		overview:         a.overview != nil,
		rowsLen:          len(a.rows),
		pendingCount:     len(a.renderPending),
		canvasThumbs:     len(a.canvas.thumbs),
		canvasTiles:      len(a.canvas.tiles),
		canvasAsked:      len(a.canvas.asked),
		hasWorker:        a.renderWorker != nil,
	}
	if a.prefetchValid && a.lastPrefetch == key {
		return
	}
	a.trimCachesAt = time.Now().Add(cacheTrimDelay)
	if a.overview != nil {
		a.prefetchOverviewThumbnails()
		key.pendingCount = len(a.renderPending)
		key.canvasAsked = len(a.canvas.asked)
		a.lastPrefetch, a.prefetchValid = key, true
		return
	}
	viewport := sdl.FRect{W: float32(viewportW), H: float32(viewportH)}
	margin := 0.0
	if a.renderMode != renderSingle {
		margin = math.Max(a.renderMargin()*2, float64(viewportH))
	}
	area := sdl.FRect{Y: float32(-margin), W: viewport.W, H: viewport.H + float32(2*margin)}

	visible, prefetch := a.visibleTiles[:0], a.nearbyTiles[:0]
	a.forEachDisplayedPage(margin, func(page int, x, y float64) {
		pageRect := mupdf.DeviceRect(a.pageMetrics[page].bounds, scale)
		onScreen := a.pageDeviceArea(page, x, y, viewport, scale)
		a.coveringTiles = tilesCovering(a.coveringTiles[:0], pageRect, a.pageDeviceArea(page, x, y, area, scale))
		for _, pt := range a.coveringTiles {
			rect := tileRect(pageRect, pt.X, pt.Y)
			c := tileCandidate{key: tileKey{page: page, scale: scale, x: pt.X, y: pt.Y, version: a.tileVersion(page)}, rect: rect, distance: rectDistance(rect, onScreen)}
			if c.distance == 0 {
				visible = append(visible, c)
			} else {
				prefetch = append(prefetch, c)
			}
		}
	})

	a.visibleTiles, a.nearbyTiles = visible, prefetch
	a.setWantedTiles(visible, prefetch)

	for _, c := range visible {
		a.requestTile(c.key, c.rect, 0)
	}
	if len(visible) == 0 {
		// The loader waits for a first tile, which pages laid out before
		// their metrics load cannot give.
		a.startPendingMetricLoader()
	}
	a.requestCanvasRenders()
	if a.hasPendingVisibleRender() {
		a.preemptNonVisibleRender(a.onScreenTiles)
		key.pendingCount = len(a.renderPending)
		key.canvasAsked = len(a.canvas.asked)
		a.lastPrefetch, a.prefetchValid = key, true
		return
	}
	slices.SortStableFunc(prefetch, func(x, y tileCandidate) int { return x.distance - y.distance })
	remaining := maxPendingPrefetchRenders - a.pendingBackgroundRenderCount()
	for i, c := range prefetch {
		if remaining <= 0 {
			break
		}
		if a.requestTile(c.key, c.rect, renderPrefetchPriority+i) {
			remaining--
		}
	}
	key.pendingCount = len(a.renderPending)
	key.canvasAsked = len(a.canvas.asked)
	a.lastPrefetch, a.prefetchValid = key, true
}

// trimIdleCaches drops most of what is kept from pages looked at before, once
// the view has rested on the same ones for a while. The tiles on and around
// the screen were used last, so they stay.
func (a *App) trimIdleCaches(now time.Time) {
	if a.trimCachesAt.IsZero() || now.Before(a.trimCachesAt) {
		return
	}
	a.trimCachesAt = time.Time{}
	a.cache.evictTo(a.cache.byteLimit * cacheTrimPercent / 100)
	a.doc.TrimStore(cacheTrimPercent)
	mupdf.DrainTileBufferPool()
	forgetSystemFontMap()
	go debug.FreeOSMemory()
	a.pendingRedraw = true // SDL's GPU renderer frees what was dropped as it draws the next frame
}

// setWantedTiles tells the cache and the render worker which tiles the view
// wants, unless they are those it wanted last, as from most frames of a
// scroll to the next.
func (a *App) setWantedTiles(visible, nearby []tileCandidate) {
	canvas := len(a.canvas.thumbs)+len(a.canvas.tiles) > 0
	if !canvas && a.wantedTilesUnchanged(visible, nearby) {
		return
	}
	wanted, onScreen, protected := a.wantedTiles.emptied(), a.onScreenTiles.emptied(), a.cache.protected.emptied()
	a.tileKeys = a.tileKeys[:0]
	for _, c := range visible {
		wanted[c.key], onScreen[c.key] = true, true
		protected[c.key], protected[thumbnailKey(c.key.page)] = true, true
		a.tileKeys = append(a.tileKeys, c.key)
	}
	for _, c := range nearby {
		wanted[c.key] = true
		a.tileKeys = append(a.tileKeys, c.key)
	}
	a.tileKeysVisible, a.tileKeysFor = len(visible), a.renderWorker
	if canvas {
		a.addCanvasRenders(wanted, onScreen, protected)
		a.forgetWantedTiles()
	}
	a.wantedTiles, a.onScreenTiles, a.cache.protected = wanted, onScreen, protected
	a.sendWantedTiles()
}

// sendWantedTiles tells the render worker the tiles wanted and those on
// screen, and forgets requests for others.
func (a *App) sendWantedTiles() {
	if a.renderWorker != nil {
		a.renderWorker.SetWanted(a.wantedTiles)
		a.renderWorker.SetVisible(a.onScreenTiles)
		a.renderWorker.DrainUnwanted(a.renderGeneration)
	}
	for key := range a.renderPending {
		if !a.wantedTiles[key] {
			delete(a.renderPending, key)
		}
	}
}

func (a *App) wantedTilesUnchanged(visible, nearby []tileCandidate) bool {
	if len(visible) != a.tileKeysVisible || len(visible)+len(nearby) != len(a.tileKeys) || a.tileKeysFor != a.renderWorker || a.onScreenTiles == nil {
		return false
	}
	for i, c := range visible {
		if c.key != a.tileKeys[i] {
			return false
		}
	}
	for i, c := range nearby {
		if c.key != a.tileKeys[len(visible)+i] {
			return false
		}
	}
	return true
}

// forgetWantedTiles has the next setWantedTiles set them whatever they are,
// after something else has set the tiles the cache and worker keep to.
func (a *App) forgetWantedTiles() { a.tileKeysVisible = -1 }

// forEachDisplayedPage visits the pages shown in the viewport extended
// vertically by margin, with their screen origins.
func (a *App) forEachDisplayedPage(margin float64, visit func(page int, x, y float64)) {
	if a.renderMode == renderSingle {
		if a.page < 0 || a.page >= len(a.pageToRow) {
			return
		}
		row := a.rows[a.pageToRow[a.page]]
		for i, page := range row.pages {
			x, y := a.rowPageScreenOrigin(row, i)
			visit(page, x, y)
		}
		return
	}
	_, viewportH := a.viewportSize()
	a.forEachContinuousPage(a.scrollY-margin, a.scrollY+float64(viewportH)+margin, func(page int, x, y, _, _ float64) {
		visit(page, x, y)
	})
}

// rectDistance is the gap between two rects, summed over both axes.
func rectDistance(a, b image.Rectangle) int {
	gap := func(a0, a1, b0, b1 int) int { return max(0, b0-a1, a0-b1) }
	return gap(a.Min.X, a.Max.X, b.Min.X, b.Max.X) + gap(a.Min.Y, a.Max.Y, b.Min.Y, b.Max.Y)
}

func (a *App) preemptNonVisibleRender(visible tileSet) {
	if a.renderWorker == nil {
		return
	}
	for _, key := range a.renderWorker.CancelNotVisible(visible) {
		delete(a.renderPending, key)
	}
}
