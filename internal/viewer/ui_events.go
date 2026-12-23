package viewer

import (
	"math"

	"onon/internal/config"
	"onon/internal/keys"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// Every view, onon's own and plugins', takes the keys and the pointer the
// same way, through the hooks a view sets for its own behaviour.

// viewKey handles a key pressed while view has the keys. The key goes
// first to the field or prompt typed in, then to a search of the list,
// then to the view's key hook, then to the action bound to it. The close
// action gives a panel's keys back to the document. A held key repeats only
// an action that moves, as held keys do on the page.
func (a *App) viewKey(view *uiView, e *sdl.KeyboardEvent) {
	key, ok := keyToken(e)
	if !ok || e.Type != sdl.EventKeyDown {
		return
	}
	token := keyName(key)
	defer func() {
		if a.mode != modeNormal {
			a.ignoreKeyText(key) // it opened a prompt over the view
		}
	}()
	a.actionRepeated = e.Repeat
	defer func() { a.actionRepeated = false }()
	if view.rowEdit != nil {
		a.rowEditKey(view, key, token)
		a.pendingRedraw = true
		return
	}
	if (len(view.focusOrder) > 0 || view.prompt != "") && a.handleUIControlKey(view, token) || a.handleUIEditKey(view, key, token) {
		return
	}
	if view.searchable && a.handleUIViewSearchKey(view, key, e.Repeat) {
		return
	}
	if view.keyHook != nil && !view.searching && view.keyHook(a, key, e.Repeat) {
		a.pendingRedraw = true
		return
	}
	action, bound := a.boundAction(token)
	if !view.modal && action == "close" {
		a.focusUIView(view, false)
		return
	}
	if e.Repeat && (!bound || !a.isCountableAction(action) || a.hasPrefix(token)) {
		return
	}
	if !bound {
		return
	}
	// An action held down, as pan is, ends when this key is let go.
	a.actionKeycode, a.actionRepeated = e.Key, e.Repeat
	defer func() { a.actionKeycode, a.actionRepeated = 0, false }()
	wasSearching := view.searching
	a.runUIViewAction(view, action)
	if _, typing := a.uiEditTarget(); !wasSearching && view.searching || typing && a.keyView() != view {
		a.ignoreKeyText(key)
	}
}

// handleUIViewSearchKey handles a key while view's list is being searched:
// Backspace and keys that type are the query's, and the confirm and close
// actions keep and drop it.
func (a *App) handleUIViewSearchKey(view *uiView, key keys.Key, repeat bool) bool {
	if !view.searching {
		return false
	}
	if key.Name == "BS" {
		if view.query != "" {
			runes := []rune(view.query)
			a.setUIViewQuery(view, string(runes[:len(runes)-1]))
		}
		return true
	}
	if repeat {
		return false
	}
	if _, ok := key.Text(); ok {
		return true
	}
	switch a.typingAction(key) {
	case "close":
		view.searching = false
		a.setUIViewQuery(view, "")
		return true
	case "confirm":
		view.searching = false
		return true
	}
	return false
}

// typingAction is the action bound to a key pressed while typing, when a key
// that types is only text.
func (a *App) typingAction(key keys.Key) string {
	if _, ok := key.Text(); ok {
		return ""
	}
	action, _ := a.boundAction(keyName(key))
	return action
}

// runUIViewAction runs an action bound to a key pressed in view: the
// view's own way first, then as moving or scrolling it, then as the
// action does elsewhere.
func (a *App) runUIViewAction(view *uiView, action string) {
	if view == nil || view.onAction != nil && view.onAction(a, view, action) {
		return
	}
	if a.viewScrollAction(view, action) {
		return
	}
	if delta, ok := a.listPageDelta(view, action); ok {
		a.moveUIViewSelection(view, delta)
		return
	}
	switch action {
	case "scroll_down":
		a.moveUIViewSelection(view, 1)
	case "scroll_up":
		a.moveUIViewSelection(view, -1)
	case "scroll_left":
		a.scrollUIViewBy(view, -1)
	case "scroll_right":
		a.scrollUIViewBy(view, 1)
	case "search_prompt", "search_prompt_backward":
		if view.searchable {
			view.searching = true
			a.setUIViewQuery(view, "")
		}
	case "confirm":
		// With a press to show, the row is held while the key is down
		// and chosen as it is let go.
		if a.actionKeycode != 0 && a.pressShows(view, config.MotionSelection) {
			if !a.actionRepeated {
				view.pressed, view.pressKey = true, a.actionKeycode
				a.pendingRedraw = true
			}
			return
		}
		a.activateUIView(view)
	case "close":
		// A search is closed before its list; a prompt's text is the
		// view's own, closed with it.
		if view.prompt == "" && (view.searching || view.query != "") {
			view.searching = false
			a.setUIViewQuery(view, "")
			return
		}
		a.closeUIView(view, true)
	default:
		a.runAction(action)
	}
}

func (a *App) scrollUIViewBy(view *uiView, delta int) {
	if view == nil {
		return
	}
	_, rows := view.frameGeometry(a)
	scrollUIView(view, delta, rows)
	a.pendingRedraw = true
}

func (a *App) activateUIView(view *uiView) {
	if view == nil {
		return
	}
	for _, row := range view.visibleRows() {
		if row.index != view.selected || row.disabled {
			continue
		}
		switch {
		case row.edit != nil:
			a.editRowText(view, row)
		case view.onSelect != nil:
			view.onSelect(a, row)
		}
		return
	}
}

// viewMouseEvent is the pointer at x, y in the window as a mouse hook is
// told of it, in logical pixels from the top left of what view's body
// draws, scrolled, with the region there, and whether it is in view's
// frame.
func (a *App) viewMouseEvent(view *uiView, x, y float32) (config.UIMouseEvent, bool) {
	frame, _ := view.frameGeometry(a)
	body := a.uiViewBody(view)
	scale := float64(a.px(1))
	ev := config.UIMouseEvent{
		X:      float64(x-body.X) / scale,
		Y:      (float64(y-body.Y) + view.scrollPx) / scale,
		Region: view.regionAt(x, y),
	}
	return ev, pointInFRect(x, y, frame)
}

// viewMouseButton handles a button event for view, which has the pointer
// over it, or after a press on it until the release. A press on a text
// field focuses it. Otherwise the view's mouse hook has the event first,
// then the scrollbar, then the rows; a press outside a menu closes it.
func (a *App) viewMouseButton(view *uiView, e *sdl.MouseButtonEvent) {
	ev, inside := a.viewMouseEvent(view, e.X, e.Y)
	down := e.Type == sdl.EventMouseButtonDown
	left := e.Button == uint8(sdl.ButtonLeft)
	// A press on a field or button is theirs to its release, a drag across
	// a field selecting; other buttons meanwhile are ignored.
	if down && inside && left && a.pressUIControl(view, e.X, e.Y) {
		view.pointerDown, view.pressTaken = true, true
		return
	}
	if view.pressTaken {
		if !down && left {
			view.pointerDown, view.pressTaken = false, false
			a.releaseUIControl(view, e.X, e.Y)
			a.dragUIField(view, e.X, e.Y, true)
		}
		return
	}
	if down && inside || !down && view.pointerDown {
		view.pointerDown = down
		if view.mouseHook != nil {
			ev.Type = "release"
			ev.Button, _ = mouseButtonName(e.Button)
			if down {
				ev.Type, ev.Clicks = "press", int(e.Clicks)
			}
			if view.mouseHook(a, ev) {
				return
			}
		}
	}
	if !left {
		return
	}
	if !down {
		view.draggingScrollbar = false
		// A row held by the pointer is chosen if it is let go over it.
		if view.pressed && view.pressKey == 0 {
			view.pressed = false
			a.pendingRedraw = true
			if item, ok := a.uiViewIndexAt(view, int(e.X), int(e.Y)); ok && item.index == view.pressRow {
				a.activateUIView(view)
			}
		}
		return
	}
	if a.viewStartScrollbarDrag(view, e.X, e.Y) {
		return
	}
	if item, ok := a.uiViewIndexAt(view, int(e.X), int(e.Y)); ok {
		if !item.disabled {
			view.selected = item.index
			if a.pressShows(view, config.MotionSelection) {
				view.pressed, view.pressKey, view.pressRow = true, 0, item.index
				a.pendingRedraw = true
				return
			}
			a.activateUIView(view)
		}
		return
	}
	if !inside && view.modal {
		a.closeUIView(view, true)
	}
}

// viewMouseMotion handles pointer motion for view, reporting whether it
// needs drawing again: as the pointer moves between its rows or regions,
// drags its scrollbar, or leaves it.
func (a *App) viewMouseMotion(view *uiView, e *sdl.MouseMotionEvent) bool {
	if view.pressTaken {
		return a.dragUIField(view, e.X, e.Y, false)
	}
	ev, inside := a.viewMouseEvent(view, e.X, e.Y)
	leaving := view.pointerOver && !inside && !view.pointerDown
	view.pointerOver = inside
	region := ev.Region
	if !inside {
		region = nil
	}
	redraw := region != view.hoveredRegion
	view.hoveredRegion = region
	if view.mouseHook != nil {
		if inside || view.pointerDown {
			ev.Type = "move"
			if view.mouseHook(a, ev) {
				return true
			}
		} else if leaving {
			ev.Type = "leave"
			view.mouseHook(a, ev)
			redraw = true
		}
	}
	if view.draggingScrollbar {
		a.viewDragScrollbar(view, e.Y)
		return true
	}
	return a.uiViewHover(view, int(e.X), int(e.Y)) || redraw
}

// viewWheel gives a wheel over view to its mouse hook, then scrolls what
// it draws, reporting whether either took it. A list's rows are left to
// the caller, which scrolls them smoothly where that is on.
func (a *App) viewWheel(view *uiView, w wheelInput) bool {
	ev, inside := a.viewMouseEvent(view, w.x, w.y)
	if !inside {
		return false
	}
	if view.mouseHook != nil {
		ev.Type, ev.DX, ev.DY = "wheel", float64(w.dx), -float64(w.dy)
		if view.mouseHook(a, ev) {
			return true
		}
	}
	return a.scrollViewBodyBy(view, -float64(w.dy)*float64(3*a.uiLineHeight()))
}

// scrollListByWheel scrolls view's list a row for a wheel event, as a
// list does without smooth scrolling, however far the wheel says.
func (a *App) scrollListByWheel(view *uiView, w wheelInput) {
	if w.dy != 0 {
		delta := 1
		if w.dy > 0 {
			delta = -1
		}
		a.scrollListTo(view, float64(view.scroll+delta))
	}
}

// bodyScrolls reports whether what view's draw function draws is taller
// than its body, so it, not the rows, scrolls.
func (a *App) bodyScrolls(view *uiView) bool {
	return view.drawBody != nil && view.extent > float64(a.uiViewLaidOutBody(view).H)
}

// scrollViewBodyBy scrolls what view's draw function draws by delta output
// pixels, reporting whether it had that to scroll.
func (a *App) scrollViewBodyBy(view *uiView, delta float64) bool {
	if !a.bodyScrolls(view) {
		return false
	}
	a.setViewScroll(view, view.scrollPx+delta)
	return true
}

// viewScrollAction scrolls what view's draw function draws for the
// actions that move a list, reporting whether action was one.
func (a *App) viewScrollAction(view *uiView, action string) bool {
	if len(view.rows) > 0 {
		return false
	}
	line, page := float64(3*a.uiLineHeight()), float64(a.uiViewLaidOutBody(view).H)
	delta := map[string]float64{
		"scroll_down": line, "scroll_up": -line, "next_page": page, "prev_page": -page,
		"half_page_down": page / 2, "half_page_up": -page / 2,
		"last_page": view.extent, "first_page": -view.extent,
	}
	d, ok := delta[action]
	return ok && a.scrollViewBodyBy(view, d)
}

// viewScrollRange is how much of view shows and how much there is, and
// how far it is scrolled: in rows for a list, or output pixels for what a
// draw function draws.
func (a *App) viewScrollRange(view *uiView) (shown, total int, offset float64) {
	if a.bodyScrolls(view) {
		return int(a.uiViewLaidOutBody(view).H), int(math.Ceil(view.extent)), view.scrollPx
	}
	_, rows := view.frameGeometry(a)
	return rows, len(view.visibleRows()), view.offset
}

// setViewScroll scrolls view to offset, in viewScrollRange's units.
func (a *App) setViewScroll(view *uiView, offset float64) {
	if a.bodyScrolls(view) {
		view.scrollPx = clampFloat(offset, 0, view.extent-float64(a.uiViewLaidOutBody(view).H))
		a.pendingRedraw = true
		return
	}
	a.scrollListTo(view, offset)
}

// viewScrollbar is the track and thumb of view's scrollbar, if it needs
// one.
func (a *App) viewScrollbar(view *uiView) (track, thumb sdl.FRect, ok bool) {
	area := a.uiViewBody(view)
	area.H -= 8
	shown, total, offset := a.viewScrollRange(view)
	return listScrollbarRects(area, shown, total, offset)
}

func (a *App) drawViewScrollbar(renderer *sdl.Renderer, view *uiView) {
	if _, thumb, ok := a.viewScrollbar(view); ok {
		frame, _ := view.frameGeometry(a)
		a.drawScrollbarThumb(renderer, frame, thumb)
	}
}

// viewStartScrollbarDrag starts dragging view's scrollbar at x, y, if it
// is there: from the thumb where it was grabbed, or from its middle,
// jumped to the pointer, when the track was.
func (a *App) viewStartScrollbarDrag(view *uiView, x, y float32) bool {
	track, thumb, ok := a.viewScrollbar(view)
	if !ok || !pointInFRect(x, y, track) {
		return false
	}
	if pointInFRect(x, y, thumb) {
		view.scrollbarDragOffsetY = int(y - thumb.Y)
	} else {
		view.scrollbarDragOffsetY = int(thumb.H / 2)
		a.viewDragScrollbar(view, y)
	}
	view.draggingScrollbar = true
	return true
}

func (a *App) viewDragScrollbar(view *uiView, y float32) {
	track, thumb, ok := a.viewScrollbar(view)
	if !ok {
		return
	}
	shown, total, _ := a.viewScrollRange(view)
	a.setViewScroll(view, modalListScrollbarScrollForY(track, thumb, shown, total, int(y), view.scrollbarDragOffsetY))
}

// panelAt is the topmost open panel at x, y.
func (a *App) panelAt(x, y float32) *uiView {
	panels := a.views.panels
	for i := len(panels) - 1; i >= 0; i-- {
		if rect, _ := panels[i].frameGeometry(a); panels[i].visible && pointInFRect(x, y, rect) {
			return panels[i]
		}
	}
	return nil
}

// handlePanelMouseButton gives a press over a panel to the panel, and the
// release after it, reporting whether a panel took the event. A release
// after a press elsewhere is left to the document, whose drag it ends. A
// press elsewhere takes the keys back from the panel that had them; one
// on a panel that takes keys gives them to it.
func (a *App) handlePanelMouseButton(e *sdl.MouseButtonEvent) bool {
	var view *uiView
	if e.Type == sdl.EventMouseButtonUp {
		view, a.views.pressed = a.views.pressed, nil
	} else {
		view = a.panelAt(e.X, e.Y)
		a.views.pressed = view
		if focused := a.views.focused; focused != nil && focused != view {
			a.focusUIView(focused, false)
		}
		if view != nil && view.takesKeys() {
			a.focusUIView(view, true)
		}
	}
	if view == nil {
		return false
	}
	a.viewMouseButton(view, e)
	return true
}

// handlePanelMouseMotion gives pointer motion to the panel it is over, or
// to the one a button was pressed on, reporting whether a panel took it
// and whether to draw again. The panel the pointer was last over hears of
// it leaving. Motion while a button pressed elsewhere is held, as when
// selecting text, is the document's.
func (a *App) handlePanelMouseMotion(e *sdl.MouseMotionEvent) (taken, redraw bool) {
	view := a.views.pressed
	if view == nil && e.State == 0 {
		view = a.panelAt(e.X, e.Y)
	}
	if old := a.views.hovered; old != nil && old != view && old.visible {
		redraw = a.viewMouseMotion(old, e)
	}
	a.views.hovered = view
	if view == nil {
		return false, redraw
	}
	return true, a.viewMouseMotion(view, e) || redraw
}
