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

type pageChar struct {
	r     rune
	line  int
	block int
	quad  Quad
}

// TextLayer returns page's text with the position of every character. Only
// fetching the page's display list takes the document lock; see readText.
func (d *Document) TextLayer(page int) (*TextLayer, error) {
	var layer *TextLayer
	err := d.readText(page, func(r *C.onon_renderer, list *C.fz_display_list) error {
		var err error
		layer, err = textLayerFromDisplayList(r, list)
		return err
	})
	return layer, err
}

// TextLayer extracts page's TextLayer using this renderer's private MuPDF
// context, enabling concurrent multi-page regex search.
func (r *Renderer) TextLayer(page int) (*TextLayer, error) {
	if r == nil || r.handle == nil {
		return nil, fmt.Errorf("extract page chars: renderer is closed")
	}
	list, err := r.doc.textListForRenderer(page)
	if err != nil {
		return nil, err
	}
	return textLayerFromDisplayList(r.handle, list)
}

// MatchText extracts page's text (the same string TextLayer produces), passes
// it to findRanges to locate [start, end) byte ranges, and only builds quads
// when at least one range matched — avoiding per-character quad allocations on
// pages with zero matches.
func (d *Document) MatchText(page int, findRanges func(text string) [][2]int) ([]SearchHit, error) {
	var hits []SearchHit
	err := d.readText(page, func(r *C.onon_renderer, list *C.fz_display_list) error {
		var err error
		hits, err = matchDisplayListText(r, list, findRanges)
		return err
	})
	return hits, err
}

// MatchText is Renderer's concurrent counterpart to Document.MatchText.
func (r *Renderer) MatchText(page int, findRanges func(text string) [][2]int) ([]SearchHit, error) {
	if r == nil || r.handle == nil {
		return nil, fmt.Errorf("extract page chars: renderer is closed")
	}
	list, err := r.doc.textListForRenderer(page)
	if err != nil {
		return nil, err
	}
	return matchDisplayListText(r.handle, list, findRanges)
}

func matchDisplayListText(r *C.onon_renderer, list *C.fz_display_list, findRanges func(text string) [][2]int) ([]SearchHit, error) {
	var result C.onon_char_result
	var cerr *C.char
	if C.onon_display_list_chars(r, list, &result, &cerr) == 0 {
		return nil, consumeError("extract page chars", cerr)
	}
	defer C.onon_free_char_result(&result)
	if result.char_count <= 0 || result.chars == nil {
		return nil, nil
	}
	raw := unsafe.Slice(result.chars, int(result.char_count))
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
		rn := rune(ch.c)
		b.WriteRune(rn)
		last = rn
	}
	text := b.String()
	ranges := findRanges(text)
	if len(ranges) == 0 {
		return nil, nil
	}
	layer := textLayerFromRaw(raw, text)
	hits := make([]SearchHit, 0, len(ranges))
	for _, rg := range ranges {
		if quads := layer.Quads(rg[0], rg[1]); len(quads) > 0 {
			hits = append(hits, SearchHit{Quads: quads})
		}
	}
	return hits, nil
}

func textLayerFromDisplayList(r *C.onon_renderer, list *C.fz_display_list) (*TextLayer, error) {
	var result C.onon_char_result
	var cerr *C.char
	if C.onon_display_list_chars(r, list, &result, &cerr) == 0 {
		return nil, consumeError("extract page chars", cerr)
	}
	defer C.onon_free_char_result(&result)
	if result.char_count <= 0 || result.chars == nil {
		return &TextLayer{}, nil
	}
	raw := unsafe.Slice(result.chars, int(result.char_count))
	return textLayerFromRaw(raw, ""), nil
}

func textLayerFromRaw(raw []C.onon_char, knownText string) *TextLayer {
	var b strings.Builder
	buildText := knownText == ""
	if buildText {
		b.Grow(len(raw) + len(raw)/16)
	}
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
		if buildText {
			n, _ := b.WriteRune(r)
			off += int32(n)
		} else {
			off += int32(runeUTF8Len(r))
		}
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
	if buildText {
		layer.Text = b.String()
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
