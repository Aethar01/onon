package viewer

import (
	"image/color"
	"slices"
	"sync"
	"time"

	"onon/internal/config"
	"onon/internal/instance"
	"onon/internal/mupdf"
	"onon/internal/remote"
	"onon/internal/textinput"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font"
)

type textInput = textinput.Input

type mode int

const (
	modeNormal mode = iota
	modeCommand
	modeGotoPage
	modeSearch
	modePassword
	modePrompt // a one-off question answered through a.promptState
)

// pageMetrics holds a page's geometry. bounds is what layout and rendering
// use: the full page, or its content box while margins are trimmed.
type pageMetrics struct {
	bounds     mupdf.Rect
	full       mupdf.Rect
	content    mupdf.Rect
	hasContent bool
	width      float64
	height     float64
	label      string
	loaded     bool
}

// textSelection runs from anchor on anchorPage to focus on focusPage,
// either of which may come first.
type textSelection struct {
	active     bool
	mode       mupdf.SelectMode // words or lines after a double or triple click
	anchorPage int
	anchor     mupdf.Point
	focusPage  int
	focus      mupdf.Point
	parts      []selectionPart // highlighted quads, one entry per page in order
	block      bool            // it is the text in a rectangle, as the caret selects
	// text is what parts hold once it has been asked for; see selectedText.
	text       string
	textRead   bool
	ends       [2][]mupdf.Quad      // the quads of the first and last pages, or of a block
	wholePages map[int][]mupdf.Quad // those of pages between the ends, see refreshSelection
	revision   int                  // counts the times ends changed
	lines      map[int]*joinedLines // parts as last drawn, by page
	// stale is set while the focus has moved since parts were extracted;
	// see refreshStaleSelection.
	stale bool
}

// selectionPart is what is selected on a page. Its quads are good until the
// selection changes.
type selectionPart struct {
	page     int
	quads    []mupdf.Quad
	revision int // of the quads, 0 for those of a page selected whole
}

func (s *textSelection) empty() bool { return len(s.parts) == 0 }

// clone is the part with quads of its own, to keep past the selection.
func (p selectionPart) clone() selectionPart {
	p.quads = slices.Clone(p.quads)
	return p
}

type viewportAnchor struct {
	page  int
	point mupdf.Point
	valid bool
}

// rowLayout is a row of pages. In the base rows that layout starts from,
// width is the pages' total unscaled width and gaps the screen pixels
// between them; once laid out, width is the row's full screen width.
type rowLayout struct {
	pages  []int
	x      float64
	y      float64
	width  float64
	gaps   float64
	height float64
	// Before each page in the row come gapBefore screen pixels and
	// padBefore unscaled units of blank space.
	gapBefore []float64
	padBefore []float64
	pageX     []float64
	pageY     []float64
	pageW     []float64
	pageH     []float64
}

type documentWorkers struct {
	renderWorker *renderWorker
	metricLoader *metricLoader
	searchWorker *searchWorker
}

type documentState struct {
	documentAPIMu sync.Mutex
	viewEvents    viewStateEvents
	// instanceServer is nil unless single-instance handling is enabled.
	instanceServer      *instance.Server
	instanceAddress     string
	pendingInstanceJump *instanceJump
	docPath             string // what the document is known by: a path, or a remote URI
	docFile             string // the file read: docPath, or a remote document's cached copy
	releaseCopy         func() // lets the cache remove a remote document's copy, once read no more
	docName             string
	docPassword         string
	doc                 *mupdf.Document

	pageCount      int
	page           int
	generation     int
	pageLinks      map[int][]mupdf.Link
	annots         annotationIndex
	outline        []mupdf.OutlineItem
	outlineLoading bool
	outlineReady   chan outlineLoadResult

	document documentSession

	// remoteInfo is the version of a remote document that was opened, and
	// remoteTask a fetch or save in progress.
	remoteInfo remote.Info
	remoteTask *remoteTask
}

type viewStateFields struct {
	rotation        float64
	zoom            float64
	fitMode         fitMode
	renderMode      renderMode
	scale           float64
	dualPage        bool
	firstPageOffset bool
	statusBarShown  bool
	scrollX         float64
	scrollY         float64
	altColors       bool
	trimMargins     bool
}

type spreadCacheKey struct {
	pageCount       int
	dualPage        bool
	firstPageOffset bool
}

type layoutState struct {
	rows         []rowLayout
	pageToRow    []int
	contentW     float64
	contentH     float64
	spreadKey    spreadCacheKey
	spreadsCache [][]int
	pageToSpread []int
	arenaPages   []int
	arenaFloats  []float64
	rowsBuf      []rowLayout
}

type sdlState struct {
	waker          *loopWaker
	window         *sdl.Window
	renderer       *sdl.Renderer
	cursors        map[cursorKind]*sdl.Cursor
	cursor         cursorKind // the cursor currently shown
	iconBytes      []byte
	fontFace       font.Face
	headingFace    font.Face        // heavier, for titles; may be fontFace
	uiScale        float64          // output pixels per logical pixel the UI font was loaded at
	uiFont         config.ThemeFont // the font setting the UI font was loaded from
	deferFontLoad  bool             // defer initial font load until openWindow knows display scale
	fontWarning    string           // the last font warning logged, so a reload does not repeat it
	clips          []sdl.Rect       // the clip rects withClip has in place, innermost last
	textCache      textTextureCache
	glyphAtlas     glyphAtlas
	shaders        shaderService                      // the theme's shaders
	masks          maskCache                          // the theme's shapes, rasterised
	styles         *[config.ElementCount]config.Style // the theme's styles, resolved; nil until drawn
	canvases       []*elementCanvas                   // those draw functions run on, one in another
	canvasDepth    int                                // how many are drawing
	fittedPath     []config.PathOp                    // memory for the path being drawn
	pathKeys       pathKeys                           // draw functions' paths, packed
	cornerPaths    map[cornerPath]string              // those of joined shapes, packed
	canvas         canvasCache                        // what canvases draw beyond the UI font
	rotatedRect    sdl.FRect                          // a rotated tile's, kept as the binding would allocate it
	pageBoxes      []sdl.Rect                         // where the pages drawn this frame are, while they are drawn
	shownPages     []shownPage                        // the pages drawn this frame, kept to save allocating them
	pageFill       config.Style                       // the page element's less its shadow and border
	rowStyle       config.Style                       // the swatch being drawn's
	selectedButton config.Style
	turnedStyles   turnedStyles
	shadowParts    outsideRects // where a page's shadow falls, likewise
	frameStart     time.Time    // when the current animation frame began
	// displayFrame is the window's display's refresh interval, or 0 when
	// unknown; see animationFrameDuration.
	displayFrame time.Duration
	// windowColors are the background and border last given to the
	// window's frame.
	windowColors [2]color.RGBA
	// menuBarShown is set once the menu bar shows the key bindings.
	menuBarShown bool
	// drawing is set while drawFrame runs; frameStatus is the status bar's
	// layout for that frame, once something has asked for it.
	drawing          bool
	frameStatus      statusLayout
	frameStatusValid bool
	statusText       statusText
	promptLines      []textLine // of the prompt in the status bar, as last drawn
	frameEdges       edgeLayout
	edgesMoving      []edgeItem // what edgeItemsMoving last gave, kept to save allocating it
	frameEdgesValid  bool
	// themeErrors are the theme's shapes and draw functions that failed,
	// each reported once.
	themeErrors map[any]bool
	// autoscrollMarker is the drawn autoscroll anchor, for the size and
	// axes in autoscrollMarkerKey.
	autoscrollMarker    *sdl.Texture
	autoscrollMarkerKey autoscrollMarkerKey
	// titleBar is the window's own title bar, where the system draws none.
	titleBar *titleBar
}

// linkInputState tracks the link under the pointer.
type linkInputState struct {
	pressed *mupdf.Link
	// hoverMessage is the target shown while hovering a link, and
	// messageBeforeHover the status message it replaced.
	hoverMessage       string
	messageBeforeHover string
	overLink           bool
}

type inputState struct {
	mode             mode
	input            textInput
	ignoreText       string
	message          string
	links            linkInputState
	touch            touchState
	hints            *hintState     // non-nil while link hints are shown
	caret            *caret         // the cursor for selecting text from the keyboard; nil when not there
	overview         *overviewState // non-nil while the page overview is shown
	presentation     *presentationState
	histories        map[string]*promptHistory
	annotatedAs      string              // the entry of the annotations option last picked for text
	annotationColors map[string][3]uint8 // the colour last used for each style
	promptState      promptState         // the question asked in modePrompt
	promptPopped     bool                // the prompt has left the status bar for a box
	promptText       textLayout          // the text of a prompt of lines, as laid out
	promptScroll     [2]int              // and how far down it is scrolled, in lines
	editorToStart    func(*App)          // starts an editor once no modifier is held
	textEditor       *textEditor         // the text typed, while it is open in an editor
	printSettings    printSettings
	printResult      chan string // delivers the outcome of a print in progress
	printers         printerList
	printersFound    chan printerList // delivers a printer lookup in progress
	updateResult     chan updateCheck // delivers the outcome of :check-updates
	preview          *linkPreview
	notePreview      *notePreview
	// listedAnnotation is the one the list of them has selected.
	listedAnnotation *annotationTarget
	pointer          sdl.FPoint // last pointer position, for actions on what is under it
	inputScroll      int        // pixels the status-bar prompt is scrolled left
	// composition is what the input method is composing, shown at the
	// cursor of the text typed into until typed; textInputArea is where it
	// was last told the cursor is.
	composition    string
	textInputArea  sdl.Rect
	passwordPrompt pendingPasswordPrompt
	mouseBindings  map[string]string
	searchInput    searchMode
	sequence       []string
	sequenceAt     time.Time
	sequenceLookup map[string]string // by keys.BindingName
	// sequencePrefixes holds every proper prefix of a bound sequence, named
	// as the binding is.
	sequencePrefixes map[string]struct{}
	pendingCount     string
	pendingMark      string
	inputSource      smoothInputSource
	// lastTrackpadWheel is the SDL timestamp of the last wheel event read
	// as a trackpad's.
	lastTrackpadWheel uint64
	smoothZoom        *smoothZoomState
	smoothScroll      *smoothScrollState
}

type pendingPasswordPrompt struct {
	path string
	opts openDocumentOptions
}

type interactionState struct {
	panning    bool
	panButton  uint8
	panKeycode sdl.Keycode
	autoscroll *autoscrollState
	// swallowButtonUp is a mouse button whose press ended autoscroll, so
	// its release is ignored too.
	swallowButtonUp uint8
	mouseButton     uint8
	// actionKeycode is the key whose press is running the current action,
	// or 0.
	actionKeycode sdl.Keycode
	// actionRepeated is set while an action runs again without a fresh
	// press: for a key held down, or after the first of a count.
	actionRepeated bool
	lastKeyUpCode  sdl.Keycode
	lastKeyUpAt    time.Time
}

type uiState struct {
	pendingRedraw bool
	views         uiManager
	outlineMenu   outlineMenuState
	keybindMenu   keybindMenuState
	completion    completionState
	motion        motionState
}

type navigationState struct {
	quit        bool
	pendingOpen string
}

// jumpPosition is a place the jump list goes back or forward to: in the
// tab's document as it is laid out, by its scroll, or, in another document
// or from an earlier run of onon, by what was at the viewport's anchor.
type jumpPosition struct {
	path    string // the document, or empty for one with no file
	page    int
	scrollX float64
	scrollY float64
	anchor  viewportAnchor
	stored  bool // from an earlier run: no scroll to go by
}

// windowState is what belongs to the window rather than to the document
// a tab shows.
type windowState struct {
	// group is the windows of the process, this one among them.
	group          *windowGroup
	singleInstance bool
	// pendingInstanceCommand runs once plugins are ready at startup.
	pendingInstanceCommand string
	// The document the window opens with.
	initialDocPath    string
	initialStartPage  int
	initialPageSet    bool
	initialTabs       config.WindowTabs
	pendingNativeTabs config.WindowTabs
	// initialAlongside are the documents named with the first, which
	// open once it is on screen.
	initialAlongside []instance.Document
	// resuming is whether the window's tabs are those of an onon that quit
	// to be updated, which open whatever restore_tabs says; resumeWindows
	// are its other windows, which open once this one is on screen.
	resuming      bool
	resumeWindows []config.WindowTabs
	// remotePrompts brings questions from ssh and web servers to the event
	// loop; remotePrompt is the one being asked.
	remotePrompts chan *remotePrompt
	remotePrompt  *remotePrompt
	fullscreen    bool
	pageStep      float64
	winW          int
	winH          int
	// nativeTabbing is whether the system gathers this window into tabs,
	// as native_tabs asked when it opened; nativeInset is how far the
	// system's tab bar then covers its top, in render pixels.
	nativeTabbing bool
	nativeInset   int
	tabBar        tabBarState
	// edgeMotion is the bars and docked views moving in or out, as
	// motion.edges says.
	edgeMotion edgeMotion
	// background is set while withTab shows the viewer a tab other than
	// the one on screen, so it leaves the window alone.
	background bool
	// configGeneration counts the configurations applied, so a tab shown
	// again knows whether it missed one.
	configGeneration int
}

// editState counts a document's edits, so undo and redo know whether it
// has changes not yet written.
type editState struct {
	unsaved       bool // the document has edits not yet written
	autosaveDue   bool // an edit since autosave last looked
	discardWarned bool // the user was told that unsaved edits would be lost
	editPos       int  // see markEdited
	editEnd       int
	savedPos      int
}
