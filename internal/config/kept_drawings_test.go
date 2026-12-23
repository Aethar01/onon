package config

import (
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// drawTester draws rows with a draw function that counts its runs in the Lua
// global n.
type drawTester struct {
	*testing.T
	rt    *Runtime
	state DrawState
}

func newDrawTester(t *testing.T, body string) *drawTester {
	rt := mustLoadThemeTestConfig(t, `
n = 0
label = "a"
local read = onon.options
local theme = onon.theme
onon.theme.elements.row.draw = function(canvas, box, state)
  n = n + 1
  canvas:default()
  `+body+`
end
`)
	return &drawTester{t, rt, DrawState{Element: ElementRow, X: 5, Y: 5, W: 100, H: 20}}
}

// draw draws the row on a canvas, giving what was drawn.
func (d *drawTester) draw(canvas interface {
	Canvas
	drawn() string
}) string {
	d.Helper()
	d.state.Time += 1.0 / 60
	theme := d.rt.Config().Theme
	if err := d.rt.RunDraw(theme.Style(ElementRow).Draw.V, canvas, d.state); err != nil {
		d.Fatal(err)
	}
	return canvas.drawn()
}

func (d *drawTester) runs() int {
	return int(lua.LVAsNumber(d.rt.state.GetGlobal("n")))
}

func (c *recordingCanvas) drawn() string { return strings.Join(c.calls, "\n") }

func TestDrawingsAreKept(t *testing.T) {
	for name, body := range map[string]string{
		"shapes": `canvas:rect(0, 0, 3, box.h, "accent")
canvas:fill("M0,0 L100%,0 L50%,100% Z", "#ff000080")
canvas:stroke(canvas:path():move_to(0, 0):line_to(box.w, 0), "border", 2)`,
		"text":    `canvas:text(canvas:measure(label), 0, label, "muted")`,
		"clip":    `canvas:clip(0, 0, 5, 5) canvas:rect(0, 0, 9, 9, "accent") canvas:clip()`,
		"nothing": ``,
		"helpers": `for i, c in ipairs({ "accent", "border" }) do canvas:rect(math.floor(i * 2.5), 0, 1, 1, c .. "/" .. string.format("%d", 20)) end`,
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrawTester(t, body)
			first := d.draw(&sizedCanvas{})
			for range 20 {
				if got := d.draw(&sizedCanvas{}); got != first {
					t.Fatalf("drew\n%s\nafter\n%s", got, first)
				}
			}
			if got := d.runs(); got != 2 {
				t.Fatalf("ran %d times, want 2", got)
			}
			// Now and then it is run again to be sure.
			d.state.Time += drawingLasts
			d.draw(&sizedCanvas{})
			if got := d.runs(); got != 3 {
				t.Fatalf("ran %d times after a while, want 3", got)
			}
			// Another place is the same to a function that does not ask.
			d.state.X, d.state.Y = 50, 60
			if got := d.draw(&sizedCanvas{}); got != first || d.runs() != 3 {
				t.Fatalf("ran %d times, drawing\n%s\nelsewhere", d.runs(), got)
			}
			d.state.W = 200
			d.draw(&sizedCanvas{})
			if got := d.runs(); got != 4 {
				t.Fatalf("ran %d times for another size, want 4", got)
			}
		})
	}
}

// What a function reads that may change from one frame to the next has it run
// on every frame.
func TestDrawFunctionsReadingWhatChangesRun(t *testing.T) {
	for name, body := range map[string]string{
		"time":          `canvas:rect(state.time, 0, 1, 1, "accent")`,
		"time unused":   `local t = state.time`,
		"option":        `if read.dual_page then canvas:rect(0, 0, 1, 1, "accent") end`,
		"theme":         `canvas:rect(0, 0, 1, 1, theme.accent)`,
		"elements":      `local e = theme.elements`,
		"viewer":        `local mode = pcall(onon.page)`,
		"document":      `local path = onon.document.path`,
		"clock":         `local now = os.time()`,
		"chance":        `canvas:rect(math.random(), 0, 1, 1, "accent")`,
		"animated":      `canvas:rect(canvas:animate("x", 5), 0, 1, 1, "accent")`,
		"page":          `canvas:page(1, 0, 0, 10)`,
		"own count":     `canvas:rect(n, 0, 1, 1, "accent")`,
		"plugin module": `local id = onon.config.some_option`,
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrawTester(t, body)
			for i := range 10 {
				d.draw(&sizedCanvas{})
				if got := d.runs(); got != i+1 {
					t.Fatalf("ran %d times in %d draws", got, i+1)
				}
			}
		})
	}
}

func TestKeptDrawingsFollowChanges(t *testing.T) {
	d := newDrawTester(t, `canvas:text(0, 0, label, "muted")`)
	for range 3 {
		d.draw(&sizedCanvas{})
	}
	if _, err := d.rt.Eval(`label = "b"`); err != nil {
		t.Fatal(err)
	}
	if got := d.draw(&sizedCanvas{}); !strings.HasSuffix(got, "text b") {
		t.Fatalf("after a variable changed, drew\n%s", got)
	}

	d = newDrawTester(t, `canvas:rect(box.x, box.y, 1, 1, "accent")`)
	for range 3 {
		d.draw(&sizedCanvas{})
	}
	if d.runs() != 2 {
		t.Fatalf("ran %d times in one place, want 2", d.runs())
	}
	d.state.Y = 90
	if got := d.draw(&sizedCanvas{}); !strings.Contains(got, "M 5,90") {
		t.Fatalf("in another place, drew\n%s", got)
	}

	// The font changing changes what text measures.
	d = newDrawTester(t, `canvas:rect(0, 0, canvas:measure(label), 1, "accent")`)
	for range 3 {
		d.draw(&sizedCanvas{})
	}
	if got := d.draw(&wideCanvas{}); !strings.Contains(got, "L 30,0") {
		t.Fatalf("with another font, drew\n%s", got)
	}
}

// sizedCanvas draws text the size it measures.
type sizedCanvas struct{ recordingCanvas }

func (c *sizedCanvas) Text(x, y float64, text string, clr Color, o TextOptions) (float64, float64) {
	c.recordingCanvas.Text(x, y, text, clr, o)
	return c.Measure(text, o)
}

type wideCanvas struct{ recordingCanvas }

func (*wideCanvas) Measure(string, TextOptions) (float64, float64) { return 30, 16 }

// A function that changes what it draws now and then, for a reason onon cannot
// see, is found out when it is run to be sure, and run on every frame after.
func TestFunctionsWithHiddenStateAreNotKept(t *testing.T) {
	d := newDrawTester(t, `canvas:rect(n > 2 and n or 0, 0, 1, 1, "accent")`)
	for range 100 {
		d.draw(&sizedCanvas{})
	}
	if d.runs() > 60 {
		t.Fatalf("ran %d times before it was found out", d.runs())
	}
	before := d.runs()
	for range 50 {
		d.draw(&sizedCanvas{})
	}
	if got := d.runs() - before; got != 50 {
		t.Fatalf("ran %d times in 50 draws", got)
	}
}

func TestDrawFunctionsReadingAViewRun(t *testing.T) {
	for name, body := range map[string]string{
		"a view":   `if view:focused() then canvas:rect(0, 0, 1, 1, "accent") end`,
		"a handle": `if timer:active() then canvas:rect(0, 0, 1, 1, "accent") end`,
	} {
		d := newDrawTester(t, body)
		if err := d.rt.state.DoString(`
view = onon.ui.create({ rows = { "a" } })
timer = onon.config.timer:after(60000, function() end)`); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			d.draw(&sizedCanvas{})
		}
		if got := d.runs(); got != 5 {
			t.Errorf("one reading %s ran %d times in 5", name, got)
		}
	}
}

// viewCanvas draws a row where a view's draw function calls default, as the
// viewer does.
type viewCanvas struct {
	sizedCanvas
	d   *drawTester
	row string
}

func (c *viewCanvas) Default() { c.row = c.d.draw(&sizedCanvas{}) }

func TestElementsInAViewFollowWhatItsDrawingChanges(t *testing.T) {
	// The view is the first to draw at all, so nothing is kept for its depth.
	d := newDrawTester(t, `canvas:text(0, 0, label, "muted")`)
	fn, err := d.rt.state.LoadString(`
local canvas = ...
frames = (frames or 0) + 1
label = frames < 5 and "before" or "after"
canvas:default()`)
	if err != nil {
		t.Fatal(err)
	}
	d.rt.callbacks["view"] = fn
	for frame := 1; frame <= 6; frame++ {
		want := "before"
		if frame >= 5 {
			want = "after"
		}
		canvas := &viewCanvas{d: d}
		if _, err := d.rt.RunUIDraw("view", canvas, d.state); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(canvas.row, want) {
			t.Fatalf("frame %d drew\n%s\nwant %q in it", frame, canvas.row, want)
		}
	}
}
