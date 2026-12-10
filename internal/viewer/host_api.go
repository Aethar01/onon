package viewer

import (
	"fmt"

	"onon/internal/filepicker"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func (a *App) ExecuteAction(action string) error { return a.runBuiltinAction(action) }

func (a *App) PickDocument(extensions []string) (string, error) {
	return filepicker.PickDocument(extensions)
}

func (a *App) PickDirectory() (string, error) {
	return filepicker.PickDirectory()
}

func (a *App) Page() int { return a.page + 1 }

func (a *App) PageCount() int { return a.pageCount }

func (a *App) GotoPage(page int) error {
	if a.pageCount == 0 {
		return nil
	}
	a.alignPageToAnchor(clampInt(page-1, 0, a.pageCount-1))
	return nil
}

func (a *App) GotoDocumentPoint(page int, x, y float64) error {
	if a.pageCount == 0 {
		return nil
	}
	if page < 1 || page > a.pageCount {
		return fmt.Errorf("page %d out of range", page)
	}
	a.alignPageToDocumentPoint(page-1, x, y)
	a.pendingRedraw = true
	return nil
}

func (a *App) Message() string { return a.message }

func (a *App) SetMessage(message string) { a.message = message }

func (a *App) RunCommand(command string) error {
	a.runCommand(command)
	return nil
}

func (a *App) Mode() string {
	switch a.mode {
	case modeCommand:
		return "command"
	case modeGotoPage:
		return "goto"
	case modeSearch:
		return "search"
	default:
		return "normal"
	}
}

func (a *App) Search(query string, backward bool) error {
	mode := searchModeForward
	if backward {
		mode = searchModeBackward
	}
	a.startSearch(query, mode)
	return nil
}

func (a *App) SearchQuery() string { return a.search.query }

func (a *App) SearchMatchCount() int { return len(a.search.order) }

func (a *App) SearchMatchIndex() int {
	if a.search.current < 0 || a.search.current >= len(a.search.order) {
		return 0
	}
	return a.search.current + 1
}

func (a *App) CurrentCount() string { return a.pendingCount }

func (a *App) PendingKeys() []string { return append([]string(nil), a.sequence...) }

func (a *App) ClearPendingKeys() {
	a.sequence = nil
	a.pendingMark = ""
	a.pendingCount = ""
	if a.mode == modeNormal {
		a.message = ""
	}
}

func (a *App) FitMode() string { return a.fitMode.String() }

func (a *App) SetFitMode(name string) error {
	a.setFitMode(parseFitMode(name))
	return nil
}

func (a *App) RenderMode() string { return a.renderMode.String() }

func (a *App) SetRenderMode(name string) error {
	mode := parseRenderMode(name)
	if a.renderMode == mode {
		return nil
	}
	a.relayoutWithViewportAnchor(func() { a.renderMode = mode })
	return nil
}

func (a *App) Zoom() float64 { return a.scale }

func (a *App) SetZoom(zoom float64) error {
	if zoom <= 0 {
		return fmt.Errorf("zoom must be positive")
	}
	a.cancelSmoothZoom()
	a.relayoutWithViewportAnchor(func() {
		a.fitMode = fitManual
		a.zoom = a.clampZoom(zoom)
		a.scheduleRenderScaleTarget(a.zoom)
	})
	return nil
}

func (a *App) Rotation() float64 { return normalizeRotation(a.rotation) }

func (a *App) SetRotation(rotation float64) error {
	a.relayoutWithViewportAnchor(func() {
		a.rotation = normalizeRotation(rotation)
		a.updatePageMetricSizes()
	})
	return nil
}

func (a *App) Fullscreen() bool { return a.fullscreen }

func (a *App) SetFullscreen(fullscreen bool) error {
	a.fullscreen = fullscreen
	if a.window == nil {
		return nil
	}
	if fullscreen {
		return renderBool(sdl.SetWindowFullscreen(a.window, true), "set fullscreen")
	}
	return renderBool(sdl.SetWindowFullscreen(a.window, false), "set fullscreen")
}

func (a *App) CacheEntries() int { return len(a.cache.entries) }

func (a *App) CachePending() int { return len(a.renderPending) }

// CacheLimit is the render cache memory limit in MiB; 0 means unlimited.
func (a *App) CacheLimit() int { return int(a.cache.byteLimit >> 20) }

func (a *App) SetCacheLimit(mib int) error {
	if mib < 0 {
		return fmt.Errorf("cache limit must not be negative")
	}
	a.cache.byteLimit = int64(mib) << 20
	a.cache.evict()
	return nil
}

func (a *App) ClearCache() { a.clearCache() }
