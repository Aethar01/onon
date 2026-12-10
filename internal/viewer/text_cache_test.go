package viewer

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"golang.org/x/image/font/basicfont"
)

func TestTextTextureCacheEvictsLeastRecentlyUsed(t *testing.T) {
	var c textTextureCache
	key := func(i int) textTextureKey { return textTextureKey{text: fmt.Sprint(i)} }
	for i := range maxTextTextureCacheEntries {
		c.add(key(i), &cachedTextTexture{width: i})
	}
	c.get(key(0)) // 0 is now the most recently used
	c.add(key(-1), &cachedTextTexture{})
	if _, ok := c.get(key(1)); ok {
		t.Fatal("least recently used entry kept past the limit")
	}
	if got, ok := c.get(key(0)); !ok || got.width != 0 {
		t.Fatal("recently used entry was evicted")
	}
	if c.lru.Len() != maxTextTextureCacheEntries {
		t.Fatalf("len=%d", c.lru.Len())
	}
	c.clear()
	if _, ok := c.get(key(0)); ok || c.lru.Len() != 0 {
		t.Fatal("clear left entries")
	}
}

func TestTruncateTextFitsWidth(t *testing.T) {
	face := basicfont.Face7x13 // 7px per rune
	if got := truncateText(face, "short", 100); got != "short" {
		t.Fatalf("fitting text changed to %q", got)
	}
	if got := truncateText(face, "abcdefghijklmnop", 70); got != "abcdefg..." {
		t.Fatalf("truncated to %q, want 7 runes plus ellipsis in 70px", got)
	}
	if got := truncateText(face, "abcdef", 10); got != "a..." {
		t.Fatalf("narrow truncation = %q, want at least one rune", got)
	}
}

func BenchmarkTruncateLongRow(b *testing.B) {
	row := strings.Repeat("a long line of matched context text ", 8)
	for b.Loop() {
		truncateText(basicfont.Face7x13, row, 400)
	}
}

func TestFitStatusTextNeverOverlaps(t *testing.T) {
	face := basicfont.Face7x13
	left, right := "a fairly long status message", "12/100 continuous fit=page"
	for _, width := range []int{400, 200, 120, 60} {
		l, r := fitStatusText(face, left, right, width, 16, false)
		if w := measureText(face, l) + 16 + measureText(face, r); r != "" && w > width {
			t.Errorf("width %d: %q + %q is %dpx", width, l, r, w)
		}
	}
	if l, r := fitStatusText(face, ":open some/long/path.pdf", right, 200, 16, true); l != ":open some/long/path.pdf" || r != "" {
		t.Errorf("prompt: %q, %q; want the prompt whole and the right side hidden", l, r)
	}
}

func TestPromptScrollsToKeepCursorOnScreen(t *testing.T) {
	app := testLayoutApp(1)
	app.fontFace = basicfont.Face7x13
	app.winW = 300
	app.config.Theme.StatusBarPadding = 8
	app.config.StatusBarLeft = "{modified}{message}"
	app.mode = modeCommand
	cursorX := func() int {
		_, left := app.inputDisplay()
		return app.promptOrigin() + measureText(app.fontFace, app.inputPrefix()+left)
	}

	app.input.Set("short")
	if app.promptOrigin() != 8 {
		t.Fatalf("short input scrolled: origin %d", app.promptOrigin())
	}
	app.input.Set(strings.Repeat("long input ", 10))
	if x := cursorX(); x > app.winW-8 || x < 8 {
		t.Fatalf("cursor at x=%d is off a %dpx bar", x, app.winW)
	}
	app.input.Move(-1000) // to the start
	if app.promptOrigin() != 8 {
		t.Fatalf("moving to the start left the prompt scrolled: origin %d", app.promptOrigin())
	}
	app.input.Set("x")
	app.unsaved = true // the template now draws "[+] " before the prompt
	if got, want := app.promptOrigin(), 8+measureText(app.fontFace, "[+] "); got != want {
		t.Fatalf("origin with [+] = %d, want %d", got, want)
	}
}

func TestGlyphAtlasDrawsAndCachesGlyphs(t *testing.T) {
	surface := sdl.CreateSurface(200, 40, sdl.PixelFormatARGB8888)
	if surface == nil {
		t.Skip("no SDL surface")
	}
	defer sdl.DestroySurface(surface)
	renderer := sdl.CreateSoftwareRenderer(surface)
	if renderer == nil {
		t.Skip("no software renderer")
	}
	defer sdl.DestroyRenderer(renderer)

	var atlas glyphAtlas
	defer atlas.clear()
	handled, err := atlas.drawString(renderer, basicfont.Face7x13, "hello world", 4, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 0)
	if err != nil || !handled {
		t.Fatalf("drawString handled=%v err=%v", handled, err)
	}
	if len(atlas.pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(atlas.pages))
	}
	// Drawing a different string reusing the same glyphs adds no extra pages.
	handled, err = atlas.drawString(renderer, basicfont.Face7x13, "world hello!", 4, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 1)
	if err != nil || !handled {
		t.Fatalf("second drawString handled=%v err=%v", handled, err)
	}
	if len(atlas.pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(atlas.pages))
	}
	atlas.clear()
	if len(atlas.pages) != 0 || atlas.faces != nil {
		t.Fatalf("clear left atlas state: pages=%d faces=%v", len(atlas.pages), atlas.faces)
	}
}
