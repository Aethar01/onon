package viewer

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"onon/internal/config"
	"onon/internal/mupdf"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font/basicfont"
)

// benchUIApp is an app drawing into a software renderer 1000 by 800, with
// a 200-page document laid out and the default bindings.
func benchUIApp(tb testing.TB) *App {
	tb.Helper()
	app := testLayoutApp(200)
	app.config = config.Default()
	app.config.StatusBarLeft = "{message}"
	app.statusBarShown = true
	app.fontFace, app.headingFace = basicfont.Face7x13, basicfont.Face7x13
	app.setKeyBindings(app.config.KeyBindings)
	benchRenderer(tb, app)
	return app
}

func benchRenderer(tb testing.TB, app *App) {
	tb.Helper()
	surface := sdl.CreateSurface(1000, 800, sdl.PixelFormatARGB8888)
	app.renderer = sdl.CreateSoftwareRenderer(surface)
	if app.renderer == nil {
		tb.Skip("no software renderer")
	}
	tb.Cleanup(func() { sdl.DestroyRenderer(app.renderer); app.renderer = nil; sdl.DestroySurface(surface) })
	app.winW, app.winH = 1000, 800
	app.recomputeLayout(app.viewportSize())
}

// A step is one of what the viewer does again and again: a frame drawn, or an
// event handled. i counts them.
type step func(i int)

var sdlFlushRenderer = sdlFunction("SDL_FlushRenderer")

// benchSteps times what prepare readies, once it has been done often enough to
// have the text and shapes it draws.
func benchSteps(b *testing.B, warm int, prepare func(testing.TB) (*App, step)) {
	app, run := prepare(b)
	for i := range warm {
		run(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run(i)
		// The software renderer is not what draws on screen, so what it does
		// with what was drawn is untimed.
		b.StopTimer()
		callSDL(sdlFlushRenderer, handle(app.renderer))
		b.StartTimer()
	}
}

// Nothing the viewer does for every frame or event allocates, once the text
// and shapes it draws have been drawn before.
func TestHotPathsDoNotAllocate(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prepare func(testing.TB) (*App, step)
	}{
		{"menu", menuFrames},
		{"menu of long rows", longRowFrames},
		{"menu drawn by the theme", themeDrawnFrames},
		{"menu under the pointer", menuPointer},
		{"menu keys", menuKeys},
		{"key bindings", keybindFrames},
		{"prompt", promptFrames},
		{"prompt in a box", promptBoxFrames("none")},
		{"prompt's box rising in", promptBoxFrames("fade rise 1000000ms linear")},
		{"overview", overviewFrames},
		{"pointer on a page", documentPointer},
		{"menu fading in", movingMenu("fade 1000000ms linear", "none", "glide 80ms")},
		{"menu rising in", movingMenu("fade rise 1000000ms linear", "none", "glide 80ms")},
		{"menu zooming in", movingMenu("fade zoom 1000000ms linear", "none", "glide 80ms")},
		{"rows coming in", movingMenu("none", "fade x:-8px 1000000ms linear stagger:10ms", "glide 80ms")},
		{"selection changing", movingMenu("none", "none", "crossfade 1000000ms linear")},
		{"scrolling", scrollFrames(func(*App) {})},
		{"scrolling marked pages", scrollFrames(markPages)},
		{"cursor by character", caretMoves("scroll_right")},
		{"cursor by word", caretMoves("next_word")},
		{"cursor by line", caretMoves("scroll_down")},
		{"selecting text", selecting("select_text")},
		{"selecting a block", selecting("select_block")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, run := tt.prepare(t)
			const cycle = 200 // steps, after which each begins again
			steps := func() uint64 {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				for i := range cycle {
					run(i)
				}
				runtime.ReadMemStats(&after)
				return after.Mallocs - before.Mallocs
			}
			steps()
			// AllocsPerRun rounds down, which would let one in most of them by.
			// The count is the whole process's, the runtime and what earlier
			// tests left running included. A path that allocates does in every
			// cycle, so one without is enough.
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
			var counts []uint64
			for range 5 {
				n := steps()
				if n <= cycle/20 {
					return
				}
				counts = append(counts, n)
			}
			t.Errorf("%d allocations in cycles of %d", counts, cycle)
		})
	}
}

func benchRows(n int) []string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf("row %d of the menu, with some text", i)
	}
	return rows
}

// menuStep goes down 100 rows of the menu open and back up again, drawing it.
func menuStep(tb testing.TB, app *App) step {
	view := app.activeUIView()
	return func(i int) {
		app.beginMotionFrame()
		app.moveUIViewSelection(view, 1-2*(i/100%2))
		if err := app.drawUIViews(app.renderer); err != nil {
			tb.Fatal(err)
		}
	}
}

func menuFrames(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	app.showCoreList("bench", "Bench", benchRows(2000), nil)
	return app, menuStep(tb, app)
}

func BenchmarkUIMenuFrame(b *testing.B) { benchSteps(b, 1000, menuFrames) }

// longRowFrames is a menu whose rows are all cut short.
func longRowFrames(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	rows := benchRows(2000)
	for i := range rows {
		rows[i] += strings.Repeat(" that goes on", 40)
	}
	app.showCoreList("bench", "Bench", rows, nil)
	return app, menuStep(tb, app)
}

func BenchmarkUILongRowFrame(b *testing.B) { benchSteps(b, 1000, longRowFrames) }

// themeDrawnFrames is a menu whose panel and rows a theme draws. The script
// works out no numbers, for which Lua itself would allocate.
func themeDrawnFrames(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	path := filepath.Join(tb.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte(`
local function draw(canvas, box, state)
  canvas:default()
  canvas:rect(0, 0, box.w, 1, "accent", 2)
  canvas:fill("M0,0 L100%,0 L50%,100% Z", "accent/20")
  canvas:stroke("M0,100% H100%", "border", 1)
  canvas:measure("text")
end
onon.theme.elements.panel.draw = draw
onon.theme.elements.row.draw = draw
`), 0o644); err != nil {
		tb.Fatal(err)
	}
	lua, err := config.Open(path, "")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(lua.Close)
	app.runtime = lua
	app.config.Theme = lua.Config().Theme
	app.styles = nil
	app.motion.osReduced.Store(true) // the selection's glide is another case
	app.showCoreList("bench", "Bench", benchRows(2000), nil)
	if app.style(config.ElementRow).Draw.V == nil {
		tb.Fatal("the theme draws no rows")
	}
	view := app.activeUIView()
	return app, func(i int) {
		app.moveUIViewSelection(view, 1-2*(i/100%2))
		benchFrame(tb, app)
	}
}

func BenchmarkUIThemeDrawnFrame(b *testing.B) { benchSteps(b, 1000, themeDrawnFrames) }

func menuPointer(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	app.showCoreList("bench", "Bench", benchRows(2000), nil)
	rect, _ := app.activeUIView().frameGeometry(app)
	motion := &sdl.MouseMotionEvent{X: rect.X + 40}
	return app, func(i int) {
		motion.Y = rect.Y + 60 + float32(i%100)
		app.handleSDLMouseMotion(motion)
	}
}

func BenchmarkUIMenuPointer(b *testing.B) { benchSteps(b, 0, menuPointer) }

func menuKeys(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	app.showCoreList("bench", "Bench", benchRows(2000), nil)
	keys := [2]*sdl.KeyboardEvent{
		{CommonEvent: sdl.CommonEvent{Type: sdl.EventKeyDown}, Key: sdl.KeycodeDown},
		{CommonEvent: sdl.CommonEvent{Type: sdl.EventKeyDown}, Key: sdl.KeycodeUp},
	}
	return app, func(i int) { app.handleSDLKeyDown(keys[i/100%2]) }
}

func BenchmarkUIMenuKeys(b *testing.B) { benchSteps(b, 0, menuKeys) }

func keybindFrames(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	app.toggleKeybindMenu()
	return app, menuStep(tb, app)
}

func BenchmarkUIKeybindMenuFrame(b *testing.B) { benchSteps(b, 1000, keybindFrames) }

func promptFrames(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	app.mode = modeCommand
	app.input.Set("open some/long/path/to/a/document/somewhere.pdf")
	return app, func(int) {
		app.beginMotionFrame()
		app.frameStatusValid = false
		if err := app.drawStatusBar(app.renderer); err != nil {
			tb.Fatal(err)
		}
	}
}

func promptBoxFrames(panel string) func(testing.TB) (*App, step) {
	return func(tb testing.TB) (*App, step) {
		app := benchUIApp(tb)
		setMotion(tb, app, config.MotionPanel, panel)
		app.ask(promptState{label: "Note", lines: true}, "a line of the note\nand one more")
		return app, func(int) {
			app.beginMotionFrame()
			if err := app.drawFloatingPrompt(app.renderer); err != nil {
				tb.Fatal(err)
			}
		}
	}
}

// setMotion sets target's animation at every moment, as a theme writes it.
func setMotion(tb testing.TB, app *App, target config.MotionTarget, value string) {
	tb.Helper()
	p, err := config.AnimationFromString(value)
	if err != nil {
		tb.Fatal(err)
	}
	moves := &app.config.Theme.Motion.Moves[target]
	for m := range moves {
		moves[m] = p.Apply(moves[m])
	}
}

func BenchmarkUIStatusPromptFrame(b *testing.B) { benchSteps(b, 1000, promptFrames) }

func documentPointer(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	motion := &sdl.MouseMotionEvent{}
	return app, func(i int) {
		motion.X, motion.Y = float32(100+i%800), float32(100+i%600)
		app.handleSDLMouseMotion(motion)
	}
}

func BenchmarkUIDocumentPointer(b *testing.B) { benchSteps(b, 0, documentPointer) }

func BenchmarkUIViewportSize(b *testing.B) {
	benchSteps(b, 0, func(tb testing.TB) (*App, step) {
		app := benchUIApp(tb)
		return app, func(int) { _, _ = app.viewportSize() }
	})
}

func BenchmarkUIPagePointAtScreen(b *testing.B) {
	benchSteps(b, 0, func(tb testing.TB) (*App, step) {
		app := benchUIApp(tb)
		return app, func(i int) { _, _, _ = app.pagePointAtScreen(float64(400+i%100), float64(100+i%500)) }
	})
}

// A plugin's docked panel drawing text, boxes and regions through Lua on
// every frame, as a sidebar does. What it allocates is Lua's: the strings,
// tables and numbers of the script itself.
func BenchmarkUILuaPanelFrame(b *testing.B) {
	benchSteps(b, 1000, func(tb testing.TB) (*App, step) {
		app := benchUIApp(tb)
		lua, err := config.Open(tb.TempDir()+"/config.lua", "")
		if err != nil {
			tb.Fatal(err)
		}
		tb.Cleanup(lua.Close)
		app.runtime = lua
		lua.AttachHost(app)
		if _, err := lua.Eval(`
onon.ui.create({
  dock = "left", width = 220,
  draw = function(canvas, box)
    for i = 1, 20 do
      local y = (i - 1) * 24
      if canvas:region(i, 8, y, box.w - 16, 22) then canvas:rect(8, y, box.w - 16, 22, "selection", 4) end
      canvas:text(14, y + 4, "Bookmark " .. i, "foreground", { width = box.w - 28 })
    end
  end,
}):show()`); err != nil {
			tb.Fatal(err)
		}
		return app, func(int) {
			app.beginMotionFrame()
			if err := app.drawUIViews(app.renderer); err != nil {
				tb.Fatal(err)
			}
		}
	})
}

// movingMenu draws a menu while it is still moving, with the panel, its rows
// and its selection all animating.
func movingMenu(panel, rows, selection string) func(testing.TB) (*App, step) {
	return func(tb testing.TB) (*App, step) {
		app := benchUIApp(tb)
		for target, value := range map[config.MotionTarget]string{config.MotionPanel: panel, config.MotionRows: rows, config.MotionSelection: selection} {
			setMotion(tb, app, target, value)
		}
		app.showCoreList("bench", "Bench", benchRows(2000), nil)
		return app, menuStep(tb, app)
	}
}

func BenchmarkUIMenuMoving(b *testing.B) {
	for _, tc := range []struct{ name, panel, rows, selection string }{
		{"fade", "fade 1000000ms linear", "none", "glide 80ms"},
		{"offset", "fade rise 1000000ms linear", "none", "glide 80ms"},
		{"scale", "fade zoom 1000000ms linear", "none", "glide 80ms"},
		{"rows", "none", "fade x:-8px 1000000ms linear stagger:10ms", "glide 80ms"},
		{"crossfade", "none", "none", "crossfade 1000000ms linear"},
	} {
		b.Run(tc.name, func(b *testing.B) { benchSteps(b, 1000, movingMenu(tc.panel, tc.rows, tc.selection)) })
	}
}

// BenchmarkScrollFrame prepares and draws a frame of a document scrolling,
// with every tile it shows already rendered.
func BenchmarkScrollFrame(b *testing.B) { benchSteps(b, 1000, scrollFrames(func(*App) {})) }

// A page of text selected, with the cursor on it and 40 notes.
func BenchmarkScrollFrameMarked(b *testing.B) { benchSteps(b, 1000, scrollFrames(markPages)) }

func markPages(app *App) {
	selection := &app.config.Theme.Elements[config.ElementPageSelection]
	selection.Radius = config.Opt[config.Corners]{V: config.Corners{6, 6, 6, 6}, Set: true}
	selection.BorderWidth = config.Opt[float64]{V: 1, Set: true}
	selection.BorderColor = config.Opt[config.Color]{V: config.Color{Name: "accent", Alpha: 1}, Set: true}
	app.styles = nil
	for page := range app.pageCount {
		var lines [][4]float32
		var notes []mupdf.Annotation
		for line := range 40 {
			y := float32(20 + 4*line)
			lines = append(lines, [4]float32{10, y, float32(60 + 7*line%30), y + 3})
			notes = append(notes, mupdf.Annotation{Kind: mupdf.AnnotationNote, Bounds: mupdf.Rect{X0: 80, Y0: y, X1: 84, Y1: y + 4}})
		}
		app.selection.parts = append(app.selection.parts, selectionPart{page: page, quads: lineQuads(lines...)})
		app.storeAnnotations(page, notes)
	}
}

func scrollFrames(prepare func(*App)) func(testing.TB) (*App, step) {
	return func(tb testing.TB) (*App, step) {
		app := benchUIApp(tb)
		prepare(app)
		app.config.StatusBarLeft = "{page}/{total}"
		app.renderWorker = &renderWorker{workerLifecycle: newWorkerLifecycle(nil), requests: make(chan renderRequest, 128)}
		scale := app.renderScaleFor(app.scale)
		for page := range app.pageCount {
			rect := mupdf.DeviceRect(app.pageMetrics[page].bounds, scale)
			for _, pt := range tilesCovering(nil, rect, rect) {
				app.cache.add(&renderedTile{
					key:     tileKey{page: page, scale: scale, x: pt.X, y: pt.Y, version: app.tileVersion(page)},
					texture: benchTexture(app),
					rect:    tileRect(rect, pt.X, pt.Y), scale: scale,
				})
			}
		}
		tb.Cleanup(app.cache.clear)
		return app, func(i int) {
			app.scrollBy(0, float64(20-40*(i/100%2)))
			benchFrame(tb, app)
		}
	}
}

func benchTexture(app *App) *sdl.Texture {
	return createTexture(app.renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessStatic, 1, 1)
}

func benchFrame(tb testing.TB, app *App) {
	app.prefetchVisiblePages()
	app.pendingRedraw = true
	if err := app.drawFrame(); err != nil {
		tb.Fatal(err)
	}
	app.eventWaitTimeoutMS()
}

// overviewFrames scrolls the overview, its thumbnails rendered.
func overviewFrames(tb testing.TB) (*App, step) {
	app := benchUIApp(tb)
	app.config.StatusBarLeft = "{page}/{total}"
	app.renderWorker = &renderWorker{workerLifecycle: newWorkerLifecycle(nil), requests: make(chan renderRequest, 128)}
	for page := range app.pageCount {
		key := thumbnailKey(page)
		app.cache.add(&renderedTile{key: key, texture: benchTexture(app), rect: mupdf.DeviceRect(app.pageMetrics[page].bounds, 100), scale: 100, version: app.tileVersion(page), complete: true})
	}
	tb.Cleanup(app.cache.clear)
	app.toggleOverview()
	if app.overview == nil {
		tb.Fatal(app.message)
	}
	return app, func(i int) {
		app.scrollBy(0, float64(20-40*(i/20%2)))
		benchFrame(tb, app)
	}
}

func BenchmarkOverviewFrame(b *testing.B) { benchSteps(b, 1000, overviewFrames) }

// benchTextApp shows a document of dense pages, the cursor on its text.
func benchTextApp(tb testing.TB) *App {
	line := strings.Repeat("some words of text, ", 5)
	page := slices.Repeat([]string{line}, 50)
	app := caretApp(tb, slices.Repeat([][]string{page}, 40)...)
	benchRenderer(tb, app)
	tokens(app, "v")
	if app.caret == nil {
		tb.Fatal(app.message)
	}
	return app
}

func caretMoves(action string) func(testing.TB) (*App, step) {
	return func(tb testing.TB) (*App, step) {
		app := benchTextApp(tb)
		start := app.caret.at
		return app, func(i int) {
			if i%100 == 0 {
				app.caret.at = start
			}
			app.runAction(action)
		}
	}
}

func BenchmarkCaretMoves(b *testing.B) {
	for _, action := range []string{"scroll_right", "scroll_down", "next_word", "half_page_down"} {
		b.Run(action, func(b *testing.B) { benchSteps(b, 200, caretMoves(action)) })
	}
}

// selecting selects on from the keyboard a word at a time, as dragging does.
func selecting(mode string) func(testing.TB) (*App, step) {
	return func(tb testing.TB) (*App, step) {
		app := benchTextApp(tb)
		app.runAction(mode)
		anchor := app.caret.anchor
		return app, func(i int) {
			if i%100 == 0 {
				app.caret.at = anchor
			}
			app.runAction("next_word")
			app.refreshStaleSelection()
			app.beginMotionFrame()
			app.drawSelection(app.renderer)
		}
	}
}

func BenchmarkSelectText(b *testing.B) {
	for _, mode := range []string{"select_text", "select_block"} {
		b.Run(mode, func(b *testing.B) { benchSteps(b, 200, selecting(mode)) })
	}
}

func BenchmarkVisitAnnotations(b *testing.B) {
	app := benchTextApp(b)
	app.runAction("close")
	app.annots.pages = map[int][]mupdf.Annotation{}
	app.annots.complete = true
	for page := range app.pageCount {
		annots := make([]mupdf.Annotation, 50)
		for i := range annots {
			y := float32(700 - 10*i)
			annots[i] = mupdf.Annotation{ID: i, Kind: mupdf.AnnotationNote, Bounds: mupdf.Rect{X0: 80, Y0: y, X1: 84, Y1: y + 4}}
		}
		app.annots.pages[page] = annots
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app.visitAnnotation(1)
	}
}
