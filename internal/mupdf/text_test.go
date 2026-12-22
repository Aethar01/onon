package mupdf

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode"

	"onon/internal/testpdf"
)

var wholePage = image.Rect(-1<<30, -1<<30, 1<<30, 1<<30)

func TestRenderClipsToTile(t *testing.T) {
	doc, err := Open(testpdf.Write(t, "tile"), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	info, err := doc.PageInfo(0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := DeviceRect(info.Bounds, 2), image.Rect(0, 0, 1224, 1584); got != want {
		t.Fatalf("DeviceRect = %v, want %v", got, want)
	}
	tile := image.Rect(1024, 1024, 2048, 2048)
	rendered, err := renderer.Render(0, 2, tile, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer rendered.Close()
	// The tile is clipped to the page's 1224x1584 device box.
	if rendered.X != 1024 || rendered.Y != 1024 || rendered.Image.Bounds().Dx() != 200 || rendered.Image.Bounds().Dy() != 560 {
		t.Fatalf("tile at (%d,%d) size %v", rendered.X, rendered.Y, rendered.Image.Bounds().Size())
	}
	empty, err := renderer.Render(0, 2, image.Rect(5000, 5000, 6000, 6000), 8)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Image.Bounds().Dx() != 0 {
		t.Fatalf("tile outside the page rendered %v", empty.Image.Bounds())
	}
}

type pageChar struct {
	r     rune
	line  int
	block int
	quad  Quad
}

func newTextLayer(chars []pageChar) *TextLayer {
	var b strings.Builder
	b.Grow(len(chars) + len(chars)/16)
	layer := &TextLayer{
		chars:   make([]layerChar, 0, len(chars)),
		offsets: make([]int32, 0, len(chars)),
	}
	add := func(r rune, c layerChar) {
		layer.offsets = append(layer.offsets, int32(b.Len()))
		layer.chars = append(layer.chars, c)
		b.WriteRune(r)
	}
	last := rune(0)
	for i, ch := range chars {
		if i > 0 && ch.line != chars[i-1].line {
			switch {
			case ch.block != chars[i-1].block:
				add('\n', layerChar{line: -1})
			case !unicode.IsSpace(last):
				add(' ', layerChar{line: -1})
			}
		}
		q := quad32{
			ulX: float32(ch.quad.UL.X), ulY: float32(ch.quad.UL.Y),
			urX: float32(ch.quad.UR.X), urY: float32(ch.quad.UR.Y),
			llX: float32(ch.quad.LL.X), llY: float32(ch.quad.LL.Y),
			lrX: float32(ch.quad.LR.X), lrY: float32(ch.quad.LR.Y),
		}
		add(ch.r, layerChar{quad: q, line: int32(ch.line)})
		last = ch.r
	}
	layer.Text = b.String()
	return layer
}

func TestTextLayerQuadsMergePerLine(t *testing.T) {
	q := func(x0, x1 float64) Quad {
		return Quad{UL: Point{X: x0}, LL: Point{X: x0, Y: 10}, UR: Point{X: x1}, LR: Point{X: x1, Y: 10}}
	}
	layer := newTextLayer([]pageChar{
		{r: 'a', line: 0, quad: q(0, 5)},
		{r: 'b', line: 0, quad: q(5, 10)},
		{r: 'é', line: 1, quad: q(0, 5)},
		{r: 'c', line: 1, quad: q(5, 10)},
	})
	quads := layer.Quads(0, len(layer.Text))
	if len(quads) != 2 {
		t.Fatalf("got %d quads, want one per line: %+v", len(quads), quads)
	}
	if quads[0].UL.X != 0 || quads[0].UR.X != 10 {
		t.Fatalf("first line quad not merged: %+v", quads[0])
	}
	// "c" starts after the two-byte é.
	if got := layer.Quads(len("ab é"), len(layer.Text)); len(got) != 1 || got[0].UL.X != 5 {
		t.Fatalf("Quads for c = %+v", got)
	}
}

func TestMatchTextFromDocument(t *testing.T) {
	doc, err := Open(testpdf.Write(t, "hello", "world"), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	var gotText string
	hits, err := renderer.MatchText(0, func(text string) [][2]int {
		gotText = text
		return [][2]int{{0, len(text)}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotText != "hello world" {
		t.Fatalf("Text = %q", gotText)
	}
	if len(hits) != 1 || len(hits[0].Quads) != 2 {
		t.Fatalf("got hits %+v, want 1 hit with 2 quads for two lines", hits)
	}
}

// The text kept from a first search must give a second the same hits, and an
// edit must make the next search read the page again.
func TestSearchingAgainFindsTheSame(t *testing.T) {
	doc, err := Open(testpdf.WritePages(t, []string{"some hay", "a Needle"}, []string{"only hay"}), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	find := func(page int, needle string) []SearchHit {
		t.Helper()
		hits, err := renderer.SearchPage(page, needle)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	first := find(0, "needle")
	if len(first) != 1 || len(find(1, "needle")) != 0 {
		t.Fatalf("first search: %d hits on page 1, want 1", len(first))
	}
	if _, kept := doc.keptText(1); !kept {
		t.Fatal("the text of a page without a hit was not kept")
	}
	if again := find(0, "needle"); !reflect.DeepEqual(again, first) {
		t.Fatalf("second search found %+v, want %+v", again, first)
	}
	if len(find(1, "needle")) != 0 || len(find(1, "HAY")) != 1 {
		t.Fatal("searching the kept text went wrong")
	}
	if err := doc.AddHighlight(0, first[0].Quads, [3]uint8{255, 255, 0}); err != nil {
		t.Fatal(err)
	}
	if _, kept := doc.keptText(0); kept {
		t.Fatal("an edit left the text from before it")
	}
}

// Whatever MuPDF finds, mayContain must let through.
func TestMayContainIsLooserThanMuPDF(t *testing.T) {
	const text = "café CAFÉ ﬁnd straße Ωmega ω ς co-op it’s “q” Ångström e\u0301t x² ａｂ some-\nthing word\nwrap ǆ ſet 1/2 ½ ∞ + 한국어\n"
	path := filepath.Join(t.TempDir(), "text.txt")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	for _, needle := range []string{"CAFÉ", "cafe\u0301", "find", "ﬁnd", "STRAßE", "ωMEGA", "Ω", "Σ", "co-op", "it’s", "ångström", "ét", "x2", "ab", "some-thing", "word  wrap", "dž", "set", "1/2", "½", "∞", "+", "한국"} {
		p, _, err := renderer.readText(0)
		if err != nil {
			t.Fatal(err)
		}
		hits, err := p.search(needle)
		p.close()
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) > 0 && !mayContain(text, needle) {
			t.Errorf("MuPDF finds %q, but mayContain rules it out", needle)
		}
	}
	for _, needle := range []string{"zebra", "coope", "cafés"} {
		if mayContain(text, needle) {
			t.Errorf("mayContain lets %q through", needle)
		}
	}
}

func TestPageCacheEvictionKeepsPagesUsable(t *testing.T) {
	pages := make([][]string, 3*pageCacheSize)
	for i := range pages {
		pages[i] = []string{fmt.Sprintf("page %d", i+1)}
	}
	doc, err := Open(testpdf.WritePages(t, pages...), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	// Walk forward twice so every slot is evicted and reloaded.
	for pass := 0; pass < 2; pass++ {
		for page := range pages {
			rendered, err := renderer.Render(page, 0.25, wholePage, 8)
			if err != nil {
				t.Fatalf("render page %d: %v", page+1, err)
			}
			rendered.Close()
		}
	}
	sel, err := doc.ExtractSelection(0, Point{X: 0, Y: 0}, Point{X: 612, Y: 792}, SelectChars)
	if err != nil {
		t.Fatal(err)
	}
	if want := "page 1"; !strings.Contains(sel.Text, want) {
		t.Fatalf("selection after eviction = %q, want %q", sel.Text, want)
	}
	info, err := doc.PageInfo(len(pages) - 1)
	if err != nil || info.Bounds.X1 != 612 {
		t.Fatalf("PageInfo = %+v, %v", info, err)
	}
}

func TestRenderersRunConcurrentlyWithDocumentCalls(t *testing.T) {
	pages := make([][]string, 8)
	for i := range pages {
		pages[i] = []string{fmt.Sprintf("page %d", i+1), "some more text to rasterise"}
	}
	doc, err := Open(testpdf.WritePages(t, pages...), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for w := 0; w < 4; w++ {
		renderer, err := doc.NewRenderer()
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer renderer.Close()
			for i := 0; i < 20; i++ {
				rendered, err := renderer.Render((w+i)%len(pages), 1, wholePage, 8)
				if err != nil {
					errs <- err
					return
				}
				rendered.Close()
			}
		}()
	}
	text, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer text.Close()
	for i := 0; i < 20; i++ {
		if _, err := doc.ExtractSelection(i%len(pages), Point{}, Point{X: 612, Y: 792}, SelectChars); err != nil {
			t.Fatal(err)
		}
		if _, err := text.MatchText(i%len(pages), func(text string) [][2]int {
			return [][2]int{{0, len(text)}}
		}); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestImageBounds(t *testing.T) {
	doc, err := Open(testpdf.WriteImage(t), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	images, err := doc.ImageBounds(0)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Rect{X0: 100, Y0: 100, X1: 200, Y1: 200}); len(images) != 1 || images[0] != want {
		t.Fatalf("ImageBounds = %v, want [%v]", images, want)
	}
}

func TestContentBounds(t *testing.T) {
	doc, err := Open(testpdf.WriteImage(t), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	got, err := doc.ContentBounds(0)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Rect{X0: 100, Y0: 100, X1: 200, Y1: 200}); got != want {
		t.Fatalf("ContentBounds = %v, want %v", got, want)
	}
}

func TestAddHighlightRendersAndSaves(t *testing.T) {
	path := testpdf.Write(t, "hello")
	doc, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	quad := Quad{UL: Point{X: 72, Y: 80}, UR: Point{X: 150, Y: 80}, LL: Point{X: 72, Y: 95}, LR: Point{X: 150, Y: 95}}
	if err := doc.AddHighlight(0, []Quad{quad}, [3]uint8{255, 0, 0}); err != nil {
		t.Fatal(err)
	}
	copyPath := path + ".copy.pdf"
	if err := doc.Save(copyPath, path); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*Document{doc, mustOpen(t, copyPath)} {
		renderer, err := d.NewRenderer()
		if err != nil {
			t.Fatal(err)
		}
		rendered, err := renderer.Render(0, 1, image.Rect(140, 85, 145, 90), 8)
		if err != nil {
			t.Fatal(err)
		}
		px := rendered.Image.RGBAAt(0, 0) // blank page under the highlight
		if px.R < 200 || px.G > 80 || px.B > 80 {
			t.Errorf("pixel under highlight = %v, want red", px)
		}
		rendered.Close()
		renderer.Close()
	}
}

func mustOpen(t *testing.T, path string) *Document {
	t.Helper()
	doc, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(doc.Close)
	return doc
}

func TestFormWidgets(t *testing.T) {
	path := testpdf.WriteForm(t)
	doc := mustOpen(t, path)

	text, ok, err := doc.WidgetAt(0, Point{X: 150, Y: 80})
	if err != nil || !ok || text.Kind != WidgetText || text.Value != "Ada" {
		t.Fatalf("text field = %+v, %v, %v", text, ok, err)
	}
	if err := doc.SetWidgetValue(0, text.Index, "Grace"); err != nil {
		t.Fatal(err)
	}
	check, _, _ := doc.WidgetAt(0, Point{X: 107, Y: 135})
	if check.Kind != WidgetCheckbox || check.Value != "Off" {
		t.Fatalf("check box = %+v", check)
	}
	if err := doc.ToggleWidget(0, check.Index); err != nil {
		t.Fatal(err)
	}
	choice, _, _ := doc.WidgetAt(0, Point{X: 150, Y: 180})
	options, err := doc.WidgetOptions(0, choice.Index)
	if choice.Kind != WidgetChoice || err != nil || len(options) != 2 || options[1] != "Green" {
		t.Fatalf("choice = %+v options=%q err=%v", choice, options, err)
	}
	if err := doc.SetWidgetValue(0, choice.Index, "Green"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := doc.WidgetAt(0, Point{X: 400, Y: 400}); ok {
		t.Fatal("found a widget over empty page")
	}

	copyPath := path + ".filled.pdf"
	if err := doc.Save(copyPath, path); err != nil {
		t.Fatal(err)
	}
	saved := mustOpen(t, copyPath)
	for _, c := range []struct {
		at   Point
		want string
	}{{Point{X: 150, Y: 80}, "Grace"}, {Point{X: 107, Y: 135}, "Yes"}, {Point{X: 150, Y: 180}, "Green"}} {
		if w, _, _ := saved.WidgetAt(0, c.at); w.Value != c.want {
			t.Errorf("saved field at %v = %q, want %q", c.at, w.Value, c.want)
		}
	}
}

func TestUndoRedoHighlight(t *testing.T) {
	doc := mustOpen(t, testpdf.Write(t, "hello"))
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	red := func() bool {
		rendered, err := renderer.Render(0, 1, image.Rect(140, 85, 145, 90), 8)
		if err != nil {
			t.Fatal(err)
		}
		defer rendered.Close()
		return rendered.Image.RGBAAt(0, 0).G < 80
	}
	if err := doc.Undo(); err == nil || err.Error() != "nothing to undo" {
		t.Fatalf("Undo with no edits = %v", err)
	}
	quad := Quad{UL: Point{X: 72, Y: 80}, UR: Point{X: 150, Y: 80}, LL: Point{X: 72, Y: 95}, LR: Point{X: 150, Y: 95}}
	if err := doc.AddHighlight(0, []Quad{quad}, [3]uint8{255, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if !red() {
		t.Fatal("highlight not drawn")
	}
	if err := doc.Undo(); err != nil || red() {
		t.Fatalf("after undo: err=%v highlighted=%v", err, red())
	}
	if err := doc.Redo(); err != nil || !red() {
		t.Fatalf("after redo: err=%v highlighted=%v", err, red())
	}
}

func TestUndoFormEdit(t *testing.T) {
	doc := mustOpen(t, testpdf.WriteForm(t))
	at := Point{X: 150, Y: 80}
	w, _, _ := doc.WidgetAt(0, at)
	if err := doc.SetWidgetValue(0, w.Index, "Grace"); err != nil {
		t.Fatal(err)
	}
	if err := doc.Undo(); err != nil {
		t.Fatal(err)
	}
	if w, _, _ := doc.WidgetAt(0, at); w.Value != "Ada" {
		t.Fatalf("value after undo = %q, want Ada", w.Value)
	}
}

func TestFindRecolourAndDeleteAnnotation(t *testing.T) {
	doc := mustOpen(t, testpdf.Write(t, "hello"))
	quad := Quad{UL: Point{X: 72, Y: 80}, UR: Point{X: 150, Y: 80}, LL: Point{X: 72, Y: 95}, LR: Point{X: 150, Y: 95}}
	if err := doc.AddHighlight(0, []Quad{quad}, [3]uint8{255, 0, 0}); err != nil {
		t.Fatal(err)
	}
	annot, ok, err := doc.AnnotationAt(0, Point{X: 100, Y: 90})
	if err != nil || !ok || annot.Type != "Highlight" {
		t.Fatalf("AnnotationAt = %+v, %v, %v", annot, ok, err)
	}
	if _, ok, _ := doc.AnnotationAt(0, Point{X: 100, Y: 200}); ok {
		t.Fatal("found an annotation outside the highlight")
	}
	if err := doc.RecolorAnnotation(0, annot.Index, [3]uint8{0, 0, 255}); err != nil {
		t.Fatal(err)
	}
	if err := doc.DeleteAnnotation(0, annot.Index); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := doc.AnnotationAt(0, Point{X: 100, Y: 90}); ok {
		t.Fatal("annotation still there after delete")
	}
	if err := doc.Undo(); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := doc.AnnotationAt(0, Point{X: 100, Y: 90}); !ok {
		t.Fatal("undo did not restore the deleted annotation")
	}
}

func TestCancelledRenderReportsErrCancelled(t *testing.T) {
	lines := make([]string, 50)
	for i := range lines {
		lines[i] = strings.Repeat("dense text to rasterise ", 4)
	}
	doc := mustOpen(t, testpdf.Write(t, lines...))
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				renderer.Cancel()
			}
		}
	}()
	for range 200 {
		rendered, err := renderer.Render(0, 6, wholePage, 8)
		if errors.Is(err, ErrCancelled) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		rendered.Close()
	}
	t.Skip("no render was cancelled mid-flight")
}

func TestCancelBeforeRenderStartsIsKeptUntilArmed(t *testing.T) {
	doc := mustOpen(t, testpdf.Write(t, "page"))
	renderer, err := doc.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	renderer.Arm()
	renderer.Cancel()
	if _, err := renderer.Render(0, 1, wholePage, 8); !errors.Is(err, ErrCancelled) {
		t.Fatalf("render after Cancel: err = %v, want ErrCancelled", err)
	}
	renderer.Arm()
	rendered, err := renderer.Render(0, 1, wholePage, 8)
	if err != nil {
		t.Fatalf("render after Arm: %v", err)
	}
	rendered.Close()
}
