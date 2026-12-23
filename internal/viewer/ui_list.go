package viewer

import (
	"image/color"
	"math"
	"slices"
	"strings"
	"time"

	"onon/internal/config"
	"onon/internal/keys"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
)

type uiRow struct {
	index     int
	id        string
	text      string
	value     string
	secondary string
	depth     int
	marker    string
	disabled  bool
	key       string        // a key binding, drawn in a column before the text
	heading   bool          // a section title, drawn in the heading face; also disabled
	button    bool          // drawn as a button, until selected
	swatch    *config.Color // a colour sample drawn before the text
	checkbox  bool          // a check box drawn before the text, checked with checked
	checked   bool
	hint      string            // shown muted on the right while the row is selected and has no secondary
	edit      *config.UIRowEdit // choosing the row types into it; see editRow
	cells     []string          // the text in each of the view's columns
	lua       any               // the row a plugin gave, handed back to its callbacks
	// highlight is the part of text, from byte to byte, drawn in the
	// accent colour, as a search match is; empty for none.
	highlight [2]int
}

// headerText is the title of view's header and the detail drawn muted on
// its right, with the query and its count while the rows are searched.
func (v *uiView) headerText(a *App, shown int) (title, detail string) {
	if v.header != nil {
		return v.header(a, v, shown)
	}
	title, detail = v.title, v.detail
	if title == "" {
		title = "Menu"
	}
	if v.searching || v.query != "" {
		detail = strings.TrimSpace(detail + "  " + searchDetail(v.query, shown, len(v.rows)))
	}
	return title, detail
}

// searchDetail is what a header's detail says while its rows are searched:
// the query, and how many of them match it.
func searchDetail(query string, shown, total int) string {
	return "/" + query + "  " + formatCount(shown, total)
}

// uiView is a menu or panel: onon's own and plugins' alike. Its body is
// its rows, or what its draw function draws, under a header with its
// title or prompt; hooks give it behaviour of its own.
// uiViewChrome holds a view's identity, header, panel placement, and visibility.
type uiViewChrome struct {
	id         string
	owner      string
	generation int
	title      string
	// detail is drawn muted on the right of the header, after the title.
	detail string
	// header, if set, gives the header's title and detail for the rows
	// shown, in place of the title, the detail and the query.
	header   func(*App, *uiView, int) (string, string)
	empty    func(*App, *uiView) string
	headless bool           // no header: the rows or body start below the panel's padding
	element  config.Element // the panel's
	modal    bool
	stack    bool // a modal view opened over the menu open, not in its place
	place    viewPlacement
	// resizable lets the pointer drag a docked view's inner edge.
	resizable bool
	// motion, if set, is the view's own motion over the theme's.
	motion   *config.ViewMotion
	geometry viewGeometryCache // see viewGeometry
	// attachedAt is where a view attached beside a menu's row last sat,
	// kept for while the menu is gone, as the view fades out after it.
	attachedAt *sdl.FPoint
	// sizeFrom is the size, in output pixels, a view resized while shown
	// had before, which it glides from until it is the size it was given,
	// sizeTo.
	sizeFrom *sdl.FPoint
	sizeTo   sdl.FPoint
	visible  bool
}

// uiListModel holds a list view's rows, filtering, selection, scrolling, and
// inline row editing state.
type uiListModel struct {
	rows []uiRow
	// fitRows, if set, are the rows a fitted list's width is measured
	// for in place of rows, for a list whose rows come and go.
	fitRows    []uiRow
	selected   int
	scroll     int
	searchable bool
	noFilter   bool // rows stay unfiltered, for a view that sets its own for each query
	searching  bool
	query      string
	// offset is the row shown at the list's top, which may be fractional;
	// it follows scroll, the offset last followed being offsetScroll,
	// while settling. See listOffset.
	offset       float64
	offsetScroll int
	settling     bool
	offsetAt     time.Time      // when offset was last brought up to date
	filtered     uiRowFilter    // visibleRows' last result
	keyWidth     uiKeyWidth     // keyColumnWidth's last result
	contentWidth uiContentWidth // listContentWidth's last result
	// rowEdit is the row being typed into, if one is.
	rowEdit *uiRowEdit
	// columns lay out rows' cells as a table.
	columns []uiColumn
	// pointerSelected is set while the selection is where the pointer
	// passing over the rows put it, not the keys or the query.
	pointerSelected bool
	// pressed is whether the selected row is held down, by pressKey or,
	// with none, by the pointer on pressRow, when motion's selection has
	// a press: the row is chosen as it is let go.
	pressed  bool
	pressKey sdl.Keycode
	pressRow int
}

// uiCanvasBody holds a custom-drawn view's canvas callback, regions, scrolling,
// and interactive form fields/controls.
type uiCanvasBody struct {
	// drawBody draws the body in place of the rows, which the canvas's
	// default draws, returning whether to draw it again on the next frame.
	drawBody func(a *App, canvas *elementCanvas, state config.DrawState) (bool, error)
	// regions are those drawBody last named, and extent how far below the
	// body's top it drew, which scrollPx scrolls into it; all in output
	// pixels.
	regions   []uiRegion
	extent    float64
	canvas    elementCanvas // the body's, while it is drawn
	drawRows  func()        // draws the rows on it
	rowsErr   error         // of drawRows
	bodyStyle config.Style  // the element's, at full strength, while the body is drawn
	scrollPx  float64
	// fields are the text fields drawBody has drawn, and controls where
	// it last drew its buttons and check boxes. focusOrder holds what it
	// drew last that the keys can reach, in order, and focus the one they
	// go to; pressedControl is a button or check box pressed and not yet
	// let go.
	fields         map[string]*uiField
	controls       map[string]sdl.FRect
	focusOrder     []string
	focus          string
	pressedControl string
}

// uiViewPrompt holds the header prompt / search text input state of a view.
type uiViewPrompt struct {
	prompt       string
	promptInput  textInput
	promptScroll [2]int
	promptRect   sdl.FRect  // where its text was last drawn
	promptLayout textLayout // its text as last drawn
}

// uiViewPointer holds transient pointer/scrollbar interaction state for a view.
type uiViewPointer struct {
	draggingScrollbar    bool
	scrollbarDragOffsetY int
	// pointerDown is set from a press in the view to its release, and
	// pointerOver while the pointer is over it, over hoveredRegion;
	// pressTaken while the press is a field's or a button's.
	pointerDown, pointerOver, pressTaken bool
	hoveredRegion                        any
}

// uiViewHooks holds the event and lifecycle callbacks attached to a view.
type uiViewHooks struct {
	// keyHook has each key pressed while the view has the keys, but for
	// those typed into it, before the list; it reports whether it took
	// the key.
	keyHook func(a *App, key keys.Key, repeat bool) bool
	// onAction runs an action in the view's own way, reporting false for
	// actions it leaves to the list.
	onAction func(*App, *uiView, string) bool
	// mouseHook has the pointer events over the view before the list,
	// reporting whether it took the event.
	mouseHook func(a *App, ev config.UIMouseEvent) bool
	onSelect  func(*App, uiRow)
	onClose   func(*App)
	// onQueryChanged runs as the user changes the query.
	onQueryChanged func(*App, *uiView)
	// onSelectionChanged runs after an event moves the selection, which
	// was notifiedSelected when it last ran.
	onSelectionChanged func(*App, *uiView)
	notifiedSelected   int
	// onInput runs as a field's text changes, and onSubmit on Enter in a
	// field, or the prompt, whose id is empty.
	onInput, onSubmit func(a *App, id, text string)
	// onClick runs when a button or check box is clicked.
	onClick func(a *App, id string)
}

type uiView struct {
	uiViewChrome
	uiListModel
	uiCanvasBody
	uiViewPrompt
	uiViewPointer
	uiViewHooks
}

// notifySelectionChange tells the open view and panels their selection
// moved, once whatever moved it, a key, the pointer or the query, is done.
func (a *App) notifySelectionChange() {
	notify := func(view *uiView) {
		if view == nil || !view.visible || view.onSelectionChanged == nil || view.notifiedSelected == view.selected {
			return
		}
		view.notifiedSelected = view.selected
		view.onSelectionChanged(a, view)
	}
	notify(a.activeModalUIView())
	for _, view := range a.views.panels {
		notify(view)
	}
}

// uiColumn is a column of a table of rows; see config.UIColumn.
type uiColumn struct {
	title string
	width config.UISize
	fill  bool
	align string
}

// takesKeys reports whether a click gives a panel the keys: it has keys
// of its own, or text to type.
func (v *uiView) takesKeys() bool {
	return v.keyHook != nil || v.prompt != "" || len(v.focusOrder) > 0
}

type uiRowFilter struct {
	query  string
	source []uiRow
	rows   []uiRow
}

// uiKeyWidth is the widest key of rows, measured in face, and whether
// any has a swatch or check box.
type uiKeyWidth struct {
	rows               []uiRow
	face               font.Face
	width              int
	marker             int // the widest marker
	swatches, checkbox bool
}

// uiContentWidth is the width a fitted list's rows take, measured for
// rows in face with styles.
type uiContentWidth struct {
	rows   []uiRow
	face   font.Face
	styles *[config.ElementCount]config.Style
	width  int
}

type uiManager struct {
	views  map[string]*uiView
	active *uiView
	// panels are the open views that are not modal, in the order they
	// opened. They stay open as menus come and go, drawn under them.
	panels []*uiView
	// hovered is the panel the pointer was last over, and pressed the one
	// a button went down on, which has the pointer until it is let go.
	hovered, pressed *uiView
	// stack holds the modal views under the active one, which closing it
	// returns to, bottom first.
	stack []*uiView
	// focused is the panel the keys go to, while no menu is open.
	focused *uiView
	// resizing is the docked view whose edge is being dragged.
	resizing *uiView
	// layoutGen counts the changes to the panels open, which views placed
	// beside the docked ones depend on.
	layoutGen uint64
}

func (m *uiManager) add(view *uiView) {
	if m.views == nil {
		m.views = make(map[string]*uiView)
	}
	if old := m.views[view.id]; old != nil && old != view {
		m.close(old)
	}
	m.views[view.id] = view
}

func (m *uiManager) show(view *uiView) {
	m.add(view)
	view.visible = true
	if !view.modal {
		if view.place.dock != "" {
			m.layoutGen++ // the views beside it move
		}
		m.panels = append(slices.DeleteFunc(m.panels, func(p *uiView) bool { return p == view }), view)
		return
	}
	if m.active != nil && m.active != view && m.active.visible && view.stack {
		m.stack = append(m.stack, m.active)
	} else {
		for _, under := range m.stack {
			under.visible = false
		}
		m.stack = nil
		if m.active != nil && m.active != view {
			m.active.visible = false
		}
	}
	m.active = view
}

func (m *uiManager) close(view *uiView) {
	if view == nil {
		return
	}
	view.visible = false
	m.stack = slices.DeleteFunc(m.stack, func(v *uiView) bool { return v == view })
	if m.active == view {
		m.active = nil
		if n := len(m.stack); n > 0 {
			m.active, m.stack = m.stack[n-1], m.stack[:n-1]
		}
	}
	if view.place.dock != "" {
		m.layoutGen++
	}
	m.panels = slices.DeleteFunc(m.panels, func(p *uiView) bool { return p == view })
	if m.hovered == view {
		m.hovered = nil
	}
	if m.pressed == view {
		m.pressed = nil
	}
	if m.focused == view {
		m.focused = nil
	}
	if m.resizing == view {
		m.resizing = nil
	}
}

// closeAll closes the modal views, leaving the panels open.
func (m *uiManager) closeAll() {
	for _, view := range m.views {
		if view.modal {
			view.visible = false
		}
	}
	m.active = nil
	m.stack = nil
}

// visibleRows returns the rows matching the view's query, which callers must
// not modify. It runs per frame and per pointer motion, so the filtered rows
// are kept until the query changes or rows is assigned a new slice.
func (v *uiView) visibleRows() []uiRow {
	query := strings.ToLower(strings.TrimSpace(v.query))
	if query == "" || v.noFilter {
		return v.rows
	}
	if f := v.filtered; f.query == query && len(f.source) == len(v.rows) && (len(v.rows) == 0 || &f.source[0] == &v.rows[0]) {
		return f.rows
	}
	rows := make([]uiRow, 0, len(v.rows))
	for _, row := range v.rows {
		if strings.Contains(strings.ToLower(row.text), query) || strings.Contains(strings.ToLower(row.value), query) {
			rows = append(rows, row)
		}
	}
	v.filtered = uiRowFilter{query: query, source: v.rows, rows: rows}
	return rows
}

// frameGeometry is the view's frame and how many rows of a list it shows.
func (v *uiView) frameGeometry(a *App) (sdl.FRect, int) {
	return a.viewGeometry(v)
}

// viewInsets is the padding of view's panel.
func (a *App) viewInsets(view *uiView) (top, right, bottom, left float32) {
	return a.insets(a.style(view.element).Padding.V)
}

// uiViewHeadHeight is how far view's rows or body start below its top:
// below its header, if it has one, and its columns' titles.
func (a *App) uiViewHeadHeight(view *uiView) int {
	head := a.modalListHeadHeight()
	if view.headless {
		top, _, _, _ := a.viewInsets(view)
		head = int(math.Round(float64(top)))
	}
	if view.hasColumnTitles() {
		head += a.modalListRowHeight()
	}
	return head
}

func (v *uiView) hasColumnTitles() bool {
	for _, c := range v.columns {
		if c.title != "" {
			return true
		}
	}
	return false
}

// columnSpans lays view's columns out from left to right: each fixed
// column its width, a percentage being of the whole, and the rest shared
// by the others, a gap between them.
func (a *App) columnSpans(view *uiView, left, right int) [][2]int {
	gap := a.ipx(12)
	whole := right - left - gap*(len(view.columns)-1)
	fixed, fills := 0, 0
	widths := make([]int, len(view.columns))
	for i, c := range view.columns {
		if c.fill {
			fills++
			continue
		}
		widths[i] = int(math.Round(a.uiLength(c.width, float64(whole))))
		fixed += widths[i]
	}
	for i, c := range view.columns {
		if c.fill {
			widths[i] = max(0, whole-fixed) / fills
		}
	}
	spans := make([][2]int, len(widths))
	x := left
	for i, w := range widths {
		spans[i] = [2]int{x, w}
		x += w + gap
	}
	return spans
}

// drawCells draws a row's cells, or the columns' titles, in view's
// columns from left to right.
func (a *App) drawCells(renderer *sdl.Renderer, view *uiView, cells []string, left, right, baseline int, face font.Face, clr color.RGBA, bold bool) {
	for i, span := range a.columnSpans(view, left, right) {
		if i >= len(cells) {
			break
		}
		text := truncateText(face, cells[i], span[1])
		x := span[0]
		switch view.columns[i].align {
		case "center":
			x += (span[1] - measureText(face, text)) / 2
		case "right":
			x += span[1] - measureText(face, text)
		}
		a.drawTextFace(renderer, text, x, baseline, clr, bold)
	}
}

// viewBottomPadding is the space below view's last row.
func (a *App) viewBottomPadding(view *uiView) int {
	_, _, bottom, _ := a.viewInsets(view)
	return int(math.Round(float64(bottom)))
}

// uiViewLaidOutBody is view's body at the size the view is heading for,
// while it glides to one it was given: what is drawn in it is laid out as
// it will be at rest, and the view's frame, on its way there, shows as
// much of that as it has room for, rather than the body's being laid out
// again in each frame of the glide.
func (a *App) uiViewLaidOutBody(view *uiView) sdl.FRect {
	body := a.uiViewBody(view)
	if view.sizeFrom != nil {
		rect, _ := view.frameGeometry(a)
		body.W = max(0, body.W+view.sizeTo.X-rect.W)
		body.H = max(0, body.H+view.sizeTo.Y-rect.H)
	}
	return body
}

// uiViewBody is the part of view below its header, where its rows are
// drawn, or a draw function draws.
func (a *App) uiViewBody(view *uiView) sdl.FRect {
	rect, _ := view.frameGeometry(a)
	head := float32(a.uiViewHeadHeight(view))
	return sdl.FRect{X: rect.X, Y: rect.Y + head, W: rect.W, H: max(0, rect.H-head)}
}

// viewRowBox is the box of a row of view at y.
func (a *App) viewRowBox(view *uiView, panel sdl.FRect, y, rowHeight int) sdl.FRect {
	_, right, _, left := a.viewInsets(view)
	return sdl.FRect{X: panel.X + left, Y: float32(y), W: panel.W - left - right, H: float32(rowHeight)}
}

func (a *App) activeUIView() *uiView {
	if a.views.active == nil || !a.views.active.visible {
		return nil
	}
	return a.views.active
}

func (a *App) activeModalUIView() *uiView {
	view := a.activeUIView()
	if view == nil || !view.modal {
		return nil
	}
	return view
}

func (a *App) showUIView(view *uiView) {
	a.placeMenu(view)
	if view.place.dock != "" {
		a.relayoutWithViewportAnchor(func() { a.views.show(view) })
	} else {
		a.views.show(view)
	}
	items := view.visibleRows()
	if len(items) == 0 {
		view.selected = -1
		view.scroll = 0
	} else {
		uiViewSelectedRow(view, items)
	}
	a.pendingRedraw = true
}

func (a *App) closeUIView(view *uiView, callCallback bool) {
	if view == nil || !view.visible {
		return
	}
	if view.place.dock != "" {
		a.relayoutWithViewportAnchor(func() { a.views.close(view) })
	} else {
		a.views.close(view)
	}
	a.pendingRedraw = true
	a.syncTextInput()
	a.viewClosed(view, callCallback)
}

// viewClosed finishes closing view: a plugin's hears its state handed
// back and is let go, then its on_close runs, if callCallback. A view of a
// plugin generation since reloaded runs nothing, its callbacks' names now
// another generation's.
func (a *App) viewClosed(view *uiView, callCallback bool) {
	if a.staleLuaView(view) {
		return
	}
	if view.owner == "lua" {
		if a.runtime != nil {
			a.runtime.UIViewClosed(view.id, a.closingState(view))
		}
		if a.views.views[view.id] == view {
			delete(a.views.views, view.id)
		}
	}
	if callCallback && view.onClose != nil {
		view.onClose(a)
	}
}

// staleLuaView reports whether view is a plugin's from a generation since
// reloaded.
func (a *App) staleLuaView(view *uiView) bool {
	return view.owner == "lua" && a.runtime != nil && view.generation != a.runtime.Generation()
}

// closingState is view's state as it closes, for its plugin.
func (a *App) closingState(view *uiView) config.UIViewState {
	state := config.UIViewState{Fields: map[string]string{}, Selected: view.selected + 1, Query: view.query}
	for id, f := range view.fields {
		if id != rowEditField {
			state.Fields[id] = f.input.Value
		}
	}
	state.Scroll = a.UIScrollOf(view)
	state.W, state.H = a.viewSize(view)
	return state
}

func (a *App) closeAllUIViews(callCallbacks bool) {
	visible := make([]*uiView, 0, 1)
	for _, view := range a.views.views {
		if view.visible && view.modal {
			visible = append(visible, view)
		}
	}
	a.views.closeAll()
	a.pendingRedraw = true
	a.syncTextInput()
	for _, view := range visible {
		a.viewClosed(view, callCallbacks)
	}
}

// removeStaleLuaViews closes the views, and the prompt, of the Lua run before
// generation.
func (a *App) removeStaleLuaViews(generation int) {
	if g := a.promptState.generation; g != 0 && g != generation {
		a.dropPrompt()
	}
	for id, view := range a.views.views {
		if view.owner != "lua" || view.generation == generation {
			continue
		}
		delete(a.views.views, id)
		a.canvas.clearImages() // a reloaded plugin may have changed its images
		if view.visible && view.place.dock != "" {
			a.relayoutWithViewportAnchor(func() { a.views.close(view) })
		} else {
			a.views.close(view)
		}
		if state := a.smoothScrollState(); state != nil && state.modalView == view {
			a.cancelSmoothScroll()
		}
		// It does not fade out: its draw function belongs to the old
		// generation, whose callbacks' names the new one reuses.
		a.forgetViewMotion(view)
	}
}

func (a *App) setUIViewRows(view *uiView, rows []uiRow) {
	if view == nil {
		return
	}
	view.rows = rows
	if edit := view.rowEdit; edit != nil && !slices.ContainsFunc(rows, func(r uiRow) bool { return r.index == edit.row && !r.disabled }) {
		a.finishRowEdit(view, false) // its row is gone
	}
	if len(rows) == 0 {
		view.selected = -1
		view.scroll = 0
	} else {
		view.selected = clampInt(view.selected, 0, len(rows)-1)
		a.ensureUIViewSelectionVisible(view)
	}
	a.pendingRedraw = true
}

func (a *App) setUIViewQuery(view *uiView, query string) {
	if view == nil {
		return
	}
	view.query = query
	view.pointerSelected = false
	if view.onQueryChanged != nil {
		view.onQueryChanged(a, view)
	}
	a.ensureUIViewSelectionVisible(view)
	a.pendingRedraw = true
}

func (a *App) moveUIViewSelection(view *uiView, delta int) {
	if view == nil {
		return
	}
	items := view.visibleRows()
	if len(items) == 0 {
		return
	}
	view.pointerSelected = false
	row := uiViewSelectedRow(view, items)
	for next := clampInt(row+delta, 0, len(items)-1); next != row; next = clampInt(next+delta, 0, len(items)-1) {
		row = next
		if !items[row].disabled {
			break
		}
	}
	if items[row].disabled {
		return
	}
	view.selected = items[row].index
	_, rows := view.frameGeometry(a)
	view.scroll = modalListScrollForSelection(view.scroll, row, rows, len(items), a.config.ScrollOff)
	settleList(view)
	a.pendingRedraw = true
}

// listPageDelta turns the page movement actions into list movement: Page
// Up and Down move a screen of rows, and first and last page jump to the
// ends. ok is false for other actions.
func (a *App) listPageDelta(view *uiView, action string) (delta int, ok bool) {
	_, rows := view.frameGeometry(a)
	switch action {
	case "half_page_down":
		return max(1, rows/2), true
	case "half_page_up":
		return -max(1, rows/2), true
	case "next_page":
		return max(1, rows), true
	case "prev_page":
		return -max(1, rows), true
	case "last_page":
		return len(view.rows), true
	case "first_page":
		return -len(view.rows), true
	}
	return 0, false
}

func (a *App) ensureUIViewSelectionVisible(view *uiView) {
	if view == nil {
		return
	}
	items := view.visibleRows()
	if len(items) == 0 {
		view.selected = -1
		view.scroll = 0
		return
	}
	row := uiViewSelectedRow(view, items)
	_, rows := view.frameGeometry(a)
	view.scroll = modalListScrollForSelection(view.scroll, row, rows, len(items), a.config.ScrollOff)
	settleList(view)
}

func uiViewSelectedRow(view *uiView, items []uiRow) int {
	for i, item := range items {
		if item.index == view.selected && !item.disabled {
			return i
		}
	}
	start := clampInt(view.scroll, 0, len(items)-1)
	for offset := range len(items) {
		row := (start + offset) % len(items)
		if !items[row].disabled {
			view.selected = items[row].index
			return row
		}
	}
	view.selected = -1
	return start
}

func scrollUIView(view *uiView, delta, rows int) {
	if view == nil {
		return
	}
	view.scroll = clampInt(view.scroll+delta, 0, max(0, len(view.visibleRows())-rows))
}

func (a *App) drawUIView(renderer *sdl.Renderer, view *uiView) error {
	if view == nil || !view.visible {
		return nil
	}
	return a.drawUIViewFrame(renderer, view)
}

// drawUIViewFrame draws view whether or not it is open, as it is while
// it fades out.
func (a *App) drawUIViewFrame(renderer *sdl.Renderer, view *uiView) error {
	rect, _ := view.frameGeometry(a)
	draw := func() error {
		return a.drawPanel(renderer, view.element, rect, func() error { return a.drawUIViewContent(renderer, view, rect) })
	}
	if at := view.place.at; at != nil && at.Page > 0 {
		// A view pinned to a page goes under the docked views and the
		// status bar as its page does.
		return a.withClip(renderer, a.documentRect(), draw)
	}
	return draw()
}

func (a *App) drawUIViewContent(renderer *sdl.Renderer, view *uiView, rect sdl.FRect) error {
	listRect, rows := view.frameGeometry(a)
	items := view.visibleRows()
	switch {
	case view.prompt != "":
		a.drawPromptHeader(renderer, view, rect, len(items), len(view.rows))
	case !view.headless:
		title, detail := view.headerText(a, len(items))
		if err := a.drawModalListHeader(renderer, view, rect, title, detail); err != nil {
			return err
		}
	}
	if view.hasColumnTitles() {
		titles := make([]string, len(view.columns))
		for i, c := range view.columns {
			titles[i] = c.title
		}
		st := a.style(config.ElementRowDisabled)
		box := a.viewRowBox(view, rect, int(rect.Y)+a.uiViewHeadHeight(view)-a.modalListRowHeight(), a.modalListRowHeight())
		_, padRight, _, padLeft := a.insets(st.Padding.V)
		baseline := int(box.Y) + a.modalListBaselineOffset(a.modalListRowHeight())
		// The titles line up with the cells, past the rows' prefix.
		left := int(math.Round(float64(box.X+padLeft))) + a.rowPrefix(view, items, int(rect.W*0.35)).width()
		a.drawCells(renderer, view, titles, left, int(math.Round(float64(box.X+box.W-padRight))), baseline, a.styleFace(st), a.textColor(st, false), st.Bold.V)
	}
	var err error
	if view.drawBody != nil {
		err = a.drawViewBody(renderer, view, a.uiViewBody(view))
	} else {
		err = a.drawViewRows(renderer, view, listRect, rows, items)
	}
	a.drawViewScrollbar(renderer, view)
	return err
}

// drawViewRows draws a view's rows, or that it has none.
func (a *App) drawViewRows(renderer *sdl.Renderer, view *uiView, rect sdl.FRect, rows int, items []uiRow) error {
	if len(items) > 0 {
		return a.drawUIListItems(renderer, rect, rows, view, items)
	}
	if view.drawBody != nil {
		return nil // a view that draws its body has no rows to miss
	}
	empty := "No items"
	if view.empty != nil {
		empty = view.empty(a, view)
	}
	st := a.style(config.ElementRowDisabled)
	_, _, _, left := a.viewInsets(view)
	_, _, _, rowLeft := a.insets(a.style(config.ElementRow).Padding.V)
	baselineOffset := a.modalListBaselineOffset(a.modalListRowHeight())
	return a.drawText(renderer, empty, int(math.Round(float64(rect.X+left+rowLeft))), int(rect.Y)+a.uiViewHeadHeight(view)+baselineOffset, a.textColor(st, false))
}

func (a *App) drawUIListItems(renderer *sdl.Renderer, rect sdl.FRect, rows int, view *uiView, items []uiRow) error {
	if view == nil {
		return nil
	}
	rowHeight := a.modalListRowHeight()
	baselineOffset := a.modalListBaselineOffset(rowHeight)
	rows = max(1, rows)
	view.scroll = clampInt(view.scroll, 0, max(0, len(items)-rows))
	offset, shift := a.listOffset(view, rows, len(items))
	prefix := a.rowPrefix(view, items, int(rect.W*0.35))
	// Rows sit where the offset puts them, those part-way out of the list
	// cut off at its edges.
	head := a.uiViewHeadHeight(view)
	top := float64(rect.Y) + float64(head)
	rowY := func(index float64) int { return int(math.Round(top + (index-offset)*float64(rowHeight))) }
	first, last := int(math.Floor(offset)), min(len(items), int(math.Ceil(offset))+rows)
	list := sdl.FRect{X: rect.X, Y: float32(top), W: rect.W, H: float32(rows * rowHeight)}
	// The rows come in one after another as the view opens, and go as it
	// closes, each by its place among those shown.
	rowsEntering, rowsElapsed := a.viewPhase(view)
	rowsMoment := config.MomentEnter
	if !rowsEntering {
		rowsMoment = config.MomentExit
	}
	rowsAnim := a.viewAnim(view, config.MotionRows, rowsMoment)
	// Once the last row shown has come in, the rows are at rest.
	rowsMove := rowsAnim.Moves() && !(rowsEntering && rowsAnim.EndsAtRest() && rowsElapsed >= rowsAnim.Length()+rowsAnim.Stagger*float64(rows))
	rowLayer := func(index int) layer {
		if !rowsMove {
			return restLayer
		}
		box := a.viewRowBox(view, rect, rowY(float64(index)), rowHeight)
		l, _ := a.layerAt(rowsAnim, rowsElapsed-rowsAnim.Stagger*float64(max(0, index-first)), rowsEntering, layerCtx{rect: box, side: "left", auto: float64(box.W)})
		return l
	}
	// drawRow draws a row moved by dx, dy, as its layer moves it.
	drawRow := func(index, dx, dy int) error {
		item := items[index]
		y := rowY(float64(index)) + dy
		rowRect := rect
		rowRect.X += float32(dx)
		element := config.ElementRow
		switch {
		case item.heading:
			element = config.ElementHeading
		case item.index == view.selected:
			element = config.ElementRowSelected
		case item.disabled:
			element = config.ElementRowDisabled
		case item.button:
			element = config.ElementButton
		}
		st := a.style(element)
		if item.button && element == config.ElementRowSelected {
			st = a.selectedButtonStyle()
		}
		box := a.viewRowBox(view, rowRect, y, rowHeight)
		if element == config.ElementButton {
			// a framed box within the row
			inset := a.px(3)
			a.drawBox(renderer, st, sdl.FRect{X: box.X + inset, Y: box.Y + inset, W: box.W - 2*inset, H: box.H - 2*inset})
		} else if element != config.ElementRowSelected {
			a.drawBox(renderer, st, box)
		}
		_, padRight, _, padLeft := a.insets(st.Padding.V)
		face := a.styleFace(st)
		textX, textEnd := int(math.Round(float64(box.X+padLeft))), int(math.Round(float64(box.X+box.W-padRight)))
		baseline := y + baselineOffset
		if item.heading {
			if err := a.drawTextFace(renderer, truncateText(face, item.text, textEnd-textX), textX, baseline, a.textColor(st, false), st.Bold.V); err != nil {
				return err
			}
			return nil
		}
		text := item.text
		if !item.button {
			// Every row leaves the room any row's swatch, check box or
			// key takes, so their text lines up.
			size := float32(a.uiLineHeight())
			box := sdl.FRect{X: float32(textX), Y: float32(y) + (float32(rowHeight)-size)/2, W: size, H: size}
			if item.swatch != nil {
				swatchStyle := &a.rowStyle
				*swatchStyle = *a.style(config.ElementSwatch)
				swatchStyle.Fill.V = *item.swatch
				a.drawBox(renderer, swatchStyle, box)
			}
			box.X += float32(prefix.swatch)
			if item.checkbox {
				a.drawCheckbox(renderer, box, item.checked, false)
			}
			if item.key != "" {
				if err := a.drawText(renderer, a.truncateModalListText(item.key, prefix.key), textX+prefix.swatch+prefix.checkbox, baseline, a.textColor(st, true)); err != nil {
					return err
				}
			}
			textX += prefix.width() + a.depthIndent(item.depth)
			// Markers take a column of their own, so the text of rows
			// with and without one lines up.
			if item.marker != "" {
				if err := a.drawText(renderer, item.marker, textX, baseline, a.textColor(st, true)); err != nil {
					return err
				}
			}
			textX += prefix.marker
		}
		// The detail on the right takes what the text leaves it, and
		// at least 45% of a row too narrow for both.
		if edit := view.rowEdit; edit != nil && edit.row == item.index {
			// The row's value is the text being typed.
			label := truncateText(face, text, textEnd-textX)
			if err := a.drawRowText(renderer, item, label, textX, baseline, face, st); err != nil {
				return err
			}
			labelEnd := textX + measureText(face, label)
			a.drawRowEdit(renderer, view, st, face, labelEnd+a.ipx(12), textEnd, baseline)
			return nil
		}
		secondary := item.secondary
		if secondary == "" && item.index == view.selected {
			secondary = item.hint
		}
		if secondary != "" {
			room := textEnd - textX - measureText(face, text) - a.ipx(12)
			secondary = a.truncateModalListText(secondary, max(room, int(rect.W*0.45)))
		}
		secondaryWidth := measureText(a.fontFace, secondary)
		textWidth := textEnd - textX
		if secondary != "" {
			textWidth -= secondaryWidth + a.ipx(12)
		}
		if len(view.columns) > 0 && item.cells != nil {
			a.drawCells(renderer, view, item.cells, textX, textEnd, baseline, face, a.textColor(st, false), st.Bold.V)
			return nil
		}
		if err := a.drawRowText(renderer, item, truncateText(face, text, textWidth), textX, baseline, face, st); err != nil {
			return err
		}
		if secondary != "" {
			if err := a.drawText(renderer, secondary, textEnd-secondaryWidth, baseline, a.textColor(st, true)); err != nil {
				return err
			}
		}
		return nil
	}
	err := a.withClip(renderer, list, func() error {
		// The selected row's box is drawn first, gliding to it from the
		// row selected before. It moves among the rows, so it stays with
		// its row as the list scrolls, and in step with the list when
		// the list scrolls to show it. It is followed every frame, even
		// out of view, so a glide begun out of view is not lost.
		// Without a glide, the row selected before is drawn going as the
		// new one comes. The selected row comes in with its row as the
		// rows come in.
		for index, item := range items {
			if item.index == view.selected && !item.heading {
				anim := a.viewAnim(view, config.MotionSelection, selectionMoment(view.pointerSelected))
				key := tweenKey{kind: "selection", view: view}
				_, _, stretch := a.glideSpan(key, float64(index), float64(index+1), math.NaN(), math.NaN(), anim)
				loKey, hiKey := key, key
				loKey.sub |= tweenSubLo
				hiKey.sub |= tweenSubHi
				lo, hi := a.shiftTween(loKey, shift), a.shiftTween(hiKey, shift)
				st := a.style(config.ElementRowSelected)
				box := a.viewRowBox(view, rect, rowY(lo), rowHeight)
				if hi-lo != 1 {
					// Stretched as it glides, and squeezed across.
					box.H = float32(rowY(hi-1)+rowHeight) - box.Y
					x0, x1 := squeeze(float64(box.X), float64(box.X+box.W), stretch)
					box.X, box.W = float32(x0), float32(x1-x0)
				}
				ctx := layerCtx{rect: box, side: "left", auto: float64(box.W)}
				in, prev, out, leaving := a.changeLayers(tweenKey{kind: "selection change", view: view}, item.index, anim, ctx)
				press := a.pressLayer(tweenKey{kind: "selection press", view: view}, view.pressed,
					a.viewAnim(view, config.MotionSelection, config.MomentPress), ctx)
				if !leaving && in == restLayer && press == restLayer && !rowsMove {
					a.drawBox(renderer, st, box)
					break
				}
				if leaving {
					if was := slices.IndexFunc(items, func(r uiRow) bool { return r.index == prev }); was >= 0 {
						wasBox := a.viewRowBox(view, rect, rowY(float64(was)), rowHeight)
						_ = a.drawLayer(rowLayer(was), wasBox, func() error {
							return a.drawLayer(out, wasBox, func() error { a.drawBox(renderer, st, wasBox); return nil })
						})
					}
				}
				_ = a.drawLayer(rowLayer(index), box, func() error {
					return a.drawLayer(in, box, func() error {
						return a.drawLayer(press, box, func() error { a.drawBox(renderer, st, box); return nil })
					})
				})
				break
			}
		}
		for index := first; index < last; index++ {
			if !rowsMove {
				if err := drawRow(index, 0, 0); err != nil {
					return err
				}
				continue
			}
			// A row only faded and moved is drawn where it moves to, which
			// is cheaper than moving the viewport for each row.
			l := rowLayer(index)
			if l.scale == 1 && l.clip == 0 && l.squashX == 0 && l.squashY == 0 {
				if l.opacity <= 0 {
					continue
				}
				fade := a.motion.fade
				a.motion.fade = 1 - (1-fade)*min(1, l.opacity)
				err := drawRow(index, int(math.Round(l.dx)), int(math.Round(l.dy)))
				a.motion.fade = fade
				if err != nil {
					return err
				}
				continue
			}
			box := a.viewRowBox(view, rect, rowY(float64(index)), rowHeight)
			t := a.beginLayer(l, box)
			if t.skip {
				continue
			}
			err := drawRow(index, 0, 0)
			a.endLayer(&t)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return err
}

// selectedButtonStyle is a selected button row's style: the selected row's
// band, with the button's weight and, unless the theme colours selected
// text itself, its colour, so a button stays one when selected.
func (a *App) selectedButtonStyle() *config.Style {
	selected, button := &a.selectedButton, a.style(config.ElementButton)
	*selected = *a.style(config.ElementRowSelected)
	selected.Bold = button.Bold
	if !a.config.Theme.Elements[config.ElementRowSelected].Text.Set {
		selected.Text = button.Text
	}
	return selected
}

// drawRowText draws a row's text, shown as truncated, its highlight in the
// accent colour, as far as the truncation leaves it.
func (a *App) drawRowText(renderer *sdl.Renderer, item uiRow, shown string, x, baseline int, face font.Face, st *config.Style) error {
	clr := a.textColor(st, false)
	kept := len(shown)
	if shown != item.text {
		kept -= len("...") // the ellipsis truncateText ends it with
	}
	start, end := min(item.highlight[0], kept), min(item.highlight[1], kept)
	if end <= start {
		return a.drawTextFace(renderer, shown, x, baseline, clr, st.Bold.V)
	}
	accent := a.styleColor(config.Color{Name: "accent", Alpha: 1}, st.Opacity.V)
	for _, part := range [3]struct {
		text string
		clr  color.RGBA
	}{{shown[:start], clr}, {shown[start:end], accent}, {shown[end:], clr}} {
		if part.text == "" {
			continue
		}
		if err := a.drawTextFace(renderer, part.text, x, baseline, part.clr, st.Bold.V); err != nil {
			return err
		}
		x += measureText(face, part.text)
	}
	return nil
}

// listPrefix is the room the rows of a list leave before their text: for
// a swatch, a check box and the key column, each where any row has one,
// and, after a row's indent, for the widest marker.
type listPrefix struct{ swatch, checkbox, key, keyGap, marker int }

func (p listPrefix) width() int { return p.swatch + p.checkbox + p.key + p.keyGap }

// rowPrefix measures the room the rows of items leave before their text,
// the key column at most keyLimit wide.
func (a *App) rowPrefix(view *uiView, items []uiRow, keyLimit int) listPrefix {
	var p listPrefix
	if p.key = a.keyColumnWidth(view, items, keyLimit); p.key > 0 {
		p.keyGap = a.ipx(16)
	}
	size := a.uiLineHeight()
	if view.keyWidth.swatches {
		p.swatch = size + a.ipx(a.style(config.ElementSwatch).Gap.V)
	}
	if view.keyWidth.checkbox {
		p.checkbox = size + a.ipx(8)
	}
	if m := view.keyWidth.marker; m > 0 {
		p.marker = m + a.ipx(6)
	}
	return p
}

// depthIndent is how far a row at depth is set in.
func (a *App) depthIndent(depth int) int {
	return a.ipx(16) * max(0, depth)
}

// keyColumnWidth is the width of the key column: the widest key of items,
// at most limit, or 0 with no keys. It is measured once for each list of
// items view shows.
func (a *App) keyColumnWidth(view *uiView, items []uiRow, limit int) int {
	k := &view.keyWidth
	if k.face != a.fontFace || len(k.rows) != len(items) || len(items) > 0 && &k.rows[0] != &items[0] {
		*k = uiKeyWidth{rows: items, face: a.fontFace}
		for _, item := range items {
			k.swatches = k.swatches || item.swatch != nil
			k.checkbox = k.checkbox || item.checkbox
			if item.key != "" && !item.button {
				k.width = max(k.width, measureText(a.fontFace, item.key))
			}
			if item.marker != "" {
				k.marker = max(k.marker, measureText(a.fontFace, item.marker))
			}
		}
	}
	return min(k.width, limit)
}

// listContentWidth is the width a fitted list needs to show its rows
// whole, in output pixels: its widest row, details set off from the text
// by a gap, or its columns' widest cells, and its header, all within the
// panel's and the rows' padding. It is 0 for a view not fitted. All the
// rows are measured, or its fitRows, not those the query leaves, so the
// panel keeps its width while filtering.
func (a *App) listContentWidth(view *uiView) int {
	if !view.place.fit || view.drawBody != nil || view.place.dock != "" || a.fontFace == nil || a.styles == nil {
		return 0
	}
	rows := view.rows
	if view.fitRows != nil {
		rows = view.fitRows
	}
	c := &view.contentWidth
	if c.face == a.fontFace && c.styles == a.styles && len(c.rows) == len(rows) && (len(c.rows) == 0 || &c.rows[0] == &rows[0]) {
		return c.width
	}
	*c = uiContentWidth{rows: rows, face: a.fontFace, styles: a.styles}
	_, panelRight, _, panelLeft := a.viewInsets(view)
	rowStyle := a.style(config.ElementRow)
	_, rowRight, _, rowLeft := a.insets(rowStyle.Padding.V)
	headingStyle := a.style(config.ElementHeading)
	headingFace := a.styleFace(headingStyle)
	rowFace := a.styleFace(rowStyle)
	detailGap := a.ipx(32)
	widest := 0
	cells := make([]int, len(view.columns))
	for _, row := range rows {
		switch {
		case row.heading:
			widest = max(widest, measureText(headingFace, row.text))
			continue
		case len(view.columns) > 0 && row.cells != nil:
			for i := range min(len(cells), len(row.cells)) {
				cells[i] = max(cells[i], measureText(rowFace, row.cells[i]))
			}
			continue
		}
		w := a.depthIndent(row.depth) + measureText(rowFace, row.text)
		// A hint shows in place of no secondary while the row is selected,
		// so the width has room for whichever is wider.
		if detail := max(measureText(a.fontFace, row.secondary), measureText(a.fontFace, row.hint)); detail > 0 {
			w += detailGap + detail
		}
		widest = max(widest, w)
	}
	if len(view.columns) > 0 {
		w := a.ipx(12) * (len(cells) - 1)
		for i, col := range view.columns {
			cell := max(cells[i], measureText(rowFace, col.title))
			if !col.fill && !col.width.Percent {
				cell = int(math.Round(a.uiLength(col.width, 0)))
			}
			w += cell
		}
		widest = max(widest, w)
	}
	prefix := a.rowPrefix(view, rows, math.MaxInt32)
	width := int(math.Ceil(float64(panelLeft+rowLeft+rowRight+panelRight))) + prefix.width() + prefix.marker + widest
	if view.title != "" || view.detail != "" || view.header != nil {
		st := a.style(config.ElementHeader)
		_, right, _, left := a.insets(st.Padding.V)
		title, detail := view.headerText(a, len(view.rows))
		w := int(math.Ceil(float64(left+right))) + measureText(a.styleFace(st), title)
		if detail != "" {
			w += a.ipx(st.Gap.V) + measureText(a.fontFace, detail)
		}
		width = max(width, w)
	}
	c.width = width + 1 // for the rounding of the insets
	return c.width
}

// uiViewIndexAt is the row of view at x, y, which depends on how far into
// a row the list has scrolled.
func (a *App) uiViewIndexAt(view *uiView, x, y int) (uiRow, bool) {
	if view == nil {
		return uiRow{}, false
	}
	rect, rows := view.frameGeometry(a)
	rowHeight, head := a.modalListRowHeight(), a.uiViewHeadHeight(view)
	if _, ok := a.modalListRowAt(rect, rows, head, rowHeight, x, y); !ok {
		return uiRow{}, false
	}
	items := view.visibleRows()
	top := float64(rect.Y) + float64(head)
	itemIndex := int(math.Floor(view.offset + (float64(y)-top)/float64(rowHeight)))
	if itemIndex < 0 || itemIndex >= len(items) {
		return uiRow{}, false
	}
	return items[itemIndex], true
}

func (a *App) uiViewHover(view *uiView, x, y int) bool {
	if view == nil {
		return false
	}
	old := view.selected
	if item, ok := a.uiViewIndexAt(view, x, y); ok {
		if !item.disabled {
			view.selected = item.index
		}
	}
	if old != view.selected {
		view.pointerSelected = true
		return true
	}
	return false
}

func uiRowsFromConfig(rows []config.UIListRow) []uiRow {
	result := make([]uiRow, len(rows))
	for i, row := range rows {
		result[i] = uiRow{
			index: i, id: row.ID, text: row.Text, value: row.Value, secondary: row.Secondary, depth: max(0, row.Depth),
			disabled: row.Disabled || row.Heading, key: row.Key, marker: row.Marker, heading: row.Heading, swatch: row.Swatch, lua: row.Lua,
			button: row.Button, checkbox: row.Checkbox, checked: row.Checked, cells: row.Cells, edit: row.Edit, hint: row.Hint,
		}
	}
	return result
}

// showRowList replaces any open menu with a searchable menu of rows,
// at most widthPercent and heightPercent of the window. setup, which sets onSelect
// and may set the selection and hooks, runs before the view is shown.
func (a *App) showRowList(id, title string, rows []uiRow, widthPercent, heightPercent int, setup func(*uiView)) *uiView {
	a.closeAllUI()
	return a.openRowList(id, title, rows, widthPercent, heightPercent, false, setup)
}

// showRowListOver opens a menu of rows, as showRowList does, over the menu
// open and beside its selected row, which closing it returns to with its
// selection as it was.
func (a *App) showRowListOver(id, title string, rows []uiRow, widthPercent, heightPercent int, setup func(*uiView)) *uiView {
	return a.openRowList(id, title, rows, widthPercent, heightPercent, true, setup)
}

func (a *App) openRowList(id, title string, rows []uiRow, widthPercent, heightPercent int, stack bool, setup func(*uiView)) *uiView {
	view := &uiView{
		id: id, owner: "core", title: title, rows: rows, selected: min(0, len(rows)-1),
		searchable: true, modal: true, stack: stack, element: config.ElementPanel, place: menuPlace(widthPercent, heightPercent),
	}
	if under := a.activeModalUIView(); stack && under != nil {
		view.place = view.place.besideRow(under) // as a submenu of the row chosen
	}
	setup(view)
	a.showUIView(view)
	return view
}
