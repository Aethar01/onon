package mupdf

/*
#include <stdlib.h>
#include "mupdf_bridge.h"
*/
import "C"

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unsafe"
)

// TextLayer is a page's text together with the position of every character,
// so byte ranges of Text can be mapped back to highlight quads.
//
// Lines within a block are joined by a space and blocks by a newline, so
// phrases wrapped across lines still match.
type TextLayer struct {
	Text    string
	chars   []layerChar
	offsets []int32 // byte offset in Text of each chars entry
}

type quad32 struct {
	ulX, ulY float32
	urX, urY float32
	llX, llY float32
	lrX, lrY float32
}

func (q quad32) quad() Quad {
	return Quad{
		UL: Point{X: float64(q.ulX), Y: float64(q.ulY)},
		UR: Point{X: float64(q.urX), Y: float64(q.urY)},
		LL: Point{X: float64(q.llX), Y: float64(q.llY)},
		LR: Point{X: float64(q.lrX), Y: float64(q.lrY)},
	}
}

func quad32FromC(q C.onon_quad) quad32 {
	return quad32{
		ulX: float32(q.ul.x), ulY: float32(q.ul.y),
		urX: float32(q.ur.x), urY: float32(q.ur.y),
		llX: float32(q.ll.x), llY: float32(q.ll.y),
		lrX: float32(q.lr.x), lrY: float32(q.lr.y),
	}
}

type layerChar struct {
	quad quad32
	line int32 // -1 for separators inserted between lines and blocks
}

// SearchPage returns the places on page where MuPDF finds needle, on the
// renderer's own context, so that several can search at once.
func (r *Renderer) SearchPage(page int, needle string) ([]SearchHit, error) {
	if needle == "" {
		return nil, nil
	}
	return r.findText(page, func(text string) bool { return mayContain(text, needle) },
		func(p *textPage) ([]SearchHit, error) { return p.search(needle) })
}

// MatchText finds matches on page with findRanges, which gets the page's text,
// with the lines of a block joined by a space and blocks by a newline, and
// returns the [start, end) byte ranges that match.
func (r *Renderer) MatchText(page int, findRanges func(text string) [][2]int) ([]SearchHit, error) {
	var ranges [][2]int
	return r.findText(page, func(text string) bool {
		ranges = findRanges(text)
		return len(ranges) > 0
	}, func(p *textPage) ([]SearchHit, error) { return p.quads(ranges) })
}

// findText returns what find finds on page, which it need not read when the
// text kept from reading it before does not have a match.
func (r *Renderer) findText(page int, matches func(text string) bool, find func(*textPage) ([]SearchHit, error)) ([]SearchHit, error) {
	if r == nil || r.handle == nil {
		return nil, fmt.Errorf("read page text: renderer is closed")
	}
	text, known := r.doc.keptText(page)
	if known && !matches(text) {
		return nil, nil
	}
	p, version, err := r.readText(page)
	if err != nil {
		return nil, err
	}
	defer p.close()
	if !known {
		if err := p.readChars(); err != nil {
			return nil, err
		}
		text = joinChars(p.chars())
		r.doc.keepText(page, version, text)
		if !matches(text) {
			return nil, nil
		}
	}
	return find(p)
}

// textPage is a page's text as MuPDF reads it, and once readChars has run, its
// characters.
type textPage struct {
	renderer *Renderer
	page     *C.fz_stext_page
	raw      C.onon_char_result
}

// readText also returns the version of the document's text it read. Only
// fetching the page's display list takes the document lock.
func (r *Renderer) readText(page int) (*textPage, int, error) {
	list, version, err := r.doc.textList(page)
	if err != nil {
		return nil, 0, err
	}
	p := &textPage{renderer: r}
	var cerr *C.char
	if C.onon_display_list_text(r.handle, list, &p.page, &cerr) == 0 {
		return nil, 0, consumeError("read page text", cerr)
	}
	return p, version, nil
}

func (p *textPage) close() {
	C.onon_free_char_result(&p.raw)
	C.onon_drop_text_page(p.renderer.handle, p.page)
}

func (p *textPage) readChars() error {
	var cerr *C.char
	if p.raw.chars == nil && C.onon_text_page_chars(p.renderer.handle, p.page, &p.raw, &cerr) == 0 {
		return consumeError("extract page chars", cerr)
	}
	return nil
}

func (p *textPage) chars() []C.onon_char { return unsafe.Slice(p.raw.chars, int(p.raw.char_count)) }

func (p *textPage) search(needle string) ([]SearchHit, error) {
	cneedle := C.CString(needle)
	defer C.free(unsafe.Pointer(cneedle))
	var result C.onon_search_result
	var cerr *C.char
	if C.onon_search_text_page(p.renderer.handle, p.page, cneedle, &result, &cerr) == 0 {
		return nil, consumeError("search page", cerr)
	}
	defer C.onon_free_search_result(&result)
	if result.hit_count == 0 {
		return nil, nil
	}
	hits := make([]SearchHit, int(result.hit_count))
	for i, hit := range unsafe.Slice(result.hits, int(result.hit_count)) {
		hits[i].Quads = copyQuads(hit.quads, int(hit.quad_count))
	}
	return hits, nil
}

// quads returns a hit for each byte range of the page's text.
func (p *textPage) quads(ranges [][2]int) ([]SearchHit, error) {
	if err := p.readChars(); err != nil {
		return nil, err
	}
	layer := textLayerFromRaw(p.chars(), joinChars(p.chars()))
	hits := make([]SearchHit, 0, len(ranges))
	for _, rg := range ranges {
		if quads := layer.Quads(rg[0], rg[1]); len(quads) > 0 {
			hits = append(hits, SearchHit{Quads: quads})
		}
	}
	return hits, nil
}

func joinChars(raw []C.onon_char) string {
	var b strings.Builder
	b.Grow(len(raw) + len(raw)/16)
	last := rune(0)
	for i := range raw {
		ch := &raw[i]
		if i > 0 && ch.line != raw[i-1].line {
			switch {
			case ch.block != raw[i-1].block:
				b.WriteByte('\n')
			case !unicode.IsSpace(last):
				b.WriteByte(' ')
			}
		}
		last = rune(ch.c)
		b.WriteRune(last)
	}
	return b.String()
}

func textLayerFromRaw(raw []C.onon_char, knownText string) *TextLayer {
	est := len(raw) + len(raw)/32
	layer := &TextLayer{
		Text:    knownText,
		chars:   make([]layerChar, 0, est),
		offsets: make([]int32, 0, est),
	}
	off := int32(0)
	add := func(r rune, c layerChar) {
		layer.offsets = append(layer.offsets, off)
		layer.chars = append(layer.chars, c)
		off += int32(runeUTF8Len(r))
	}
	last := rune(0)
	for i := range raw {
		ch := &raw[i]
		if i > 0 && ch.line != raw[i-1].line {
			switch {
			case ch.block != raw[i-1].block:
				add('\n', layerChar{line: -1})
			case !unicode.IsSpace(last):
				add(' ', layerChar{line: -1})
			}
		}
		rn := rune(ch.c)
		add(rn, layerChar{quad: quad32FromC(ch.quad), line: int32(ch.line)})
		last = rn
	}
	return layer
}

func runeUTF8Len(r rune) int {
	switch {
	case r < 0:
		return 3 // utf8.RuneError
	case r <= 0x7f:
		return 1
	case r <= 0x7ff:
		return 2
	case r >= 0xd800 && r <= 0xdfff:
		return 3 // surrogate -> utf8.RuneError
	case r <= 0xffff:
		return 3
	case r <= 0x10ffff:
		return 4
	default:
		return 3
	}
}

// Quads returns one quad per line covered by the byte range [start, end) of
// Text, skipping separators.
func (t *TextLayer) Quads(start, end int) []Quad {
	var quads []Quad
	line := int32(-1)
	s32, e32 := int32(start), int32(end)
	idx := sort.Search(len(t.offsets), func(i int) bool { return t.offsets[i] >= s32 })
	for i := idx; i < len(t.chars) && t.offsets[i] < e32; i++ {
		c := t.chars[i]
		if c.line < 0 {
			line = -1
			continue
		}
		if c.line != line {
			quads = append(quads, c.quad.quad())
			line = c.line
			continue
		}
		last := &quads[len(quads)-1]
		last.UR = Point{X: float64(c.quad.urX), Y: float64(c.quad.urY)}
		last.LR = Point{X: float64(c.quad.lrX), Y: float64(c.quad.lrY)}
	}
	return quads
}

// Character is a character of a page's text and where it is drawn. Line and
// Block number the lines and paragraphs it is in, in reading order.
type Character struct {
	Rune  rune
	Line  int32
	Block int32
	quad  quad32 // half the size of a Quad, as a page has thousands
}

// Quad is where the character is drawn.
func (c *Character) Quad() Quad { return c.quad.quad() }

// Characters returns the characters of page's text in reading order.
func (d *Document) Characters(page int) ([]Character, error) {
	r, err := d.NewRenderer()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	p, _, err := r.readText(page)
	if err != nil {
		return nil, err
	}
	defer p.close()
	if err := p.readChars(); err != nil {
		return nil, err
	}
	chars := make([]Character, 0, len(p.chars()))
	for _, ch := range p.chars() {
		chars = append(chars, Character{Rune: rune(ch.c), Line: int32(ch.line), Block: int32(ch.block), quad: quad32FromC(ch.quad)})
	}
	return chars, nil
}
