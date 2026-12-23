package mupdf

/*
#include "mupdf_bridge.h"
*/
import "C"

import (
	"bytes"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// maxKeptText is how much page text a document keeps, enough for about ten
// thousand full pages.
const maxKeptText = 64 << 20

// pageTexts is the text of the pages searched so far, so that searching again
// reads only the pages with a match. Its zero value is empty and ready to use.
type pageTexts struct {
	byPage  map[int]string
	bytes   int
	version int // counts what is dropped, so that text read before one is not kept
}

func (t *pageTexts) clear() {
	*t = pageTexts{version: t.version + 1}
}

// forget drops page's text alone.
func (t *pageTexts) forget(page int) {
	t.bytes -= len(t.byPage[page])
	delete(t.byPage, page)
	t.version++
}

func (d *Document) keptText(page int) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	text, ok := d.texts.byPage[page]
	return text, ok
}

func (d *Document) keepText(page, version int, text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, kept := d.texts.byPage[page]; kept || version != d.texts.version || d.texts.bytes+len(text) > maxKeptText {
		return
	}
	if d.texts.byPage == nil {
		d.texts.byPage = map[int]string{}
	}
	d.texts.byPage[page] = text
	d.texts.bytes += len(text)
}

// textList returns a display list of page to read its text from, and the
// version of the document's text that is.
func (d *Document) textList(page int) (*C.fz_display_list, int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validatePageLocked(page); err != nil {
		return nil, 0, err
	}
	var list *C.fz_display_list
	var cerr *C.char
	if C.onon_page_text_list(d.handle, C.int(page), &list, &cerr) == 0 {
		return nil, 0, consumeError("page text", cerr)
	}
	return list, d.texts.version, nil
}

// mayContain reports whether MuPDF's search could find needle in text. It only
// compares letters and digits, without their case, accents or compatibility
// forms, so it is looser than MuPDF, which decides on the pages it lets through.
func mayContain(text, needle string) bool {
	folded := foldText(nil, needle)
	for _, r := range string(folded) {
		if unicode.Is(unicode.Hangul, r) { // MuPDF may compose or decompose these
			return true
		}
	}
	return bytes.Contains(foldText(make([]byte, 0, len(text)), text), folded)
}

func foldText(dst []byte, s string) []byte {
	add := func(r rune) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			dst = append(dst, string(unicode.ToLower(unicode.ToUpper(r)))...)
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if 'a' <= c && c <= 'z' || '0' <= c && c <= '9' {
				dst = append(dst, c)
			}
			i++
			continue
		}
		p := norm.NFKD.PropertiesString(s[i:])
		size := max(1, p.Size())
		form := p.Decomposition()
		if form == nil {
			form = []byte(s[i : i+size])
		}
		for _, r := range string(form) {
			add(r)
		}
		i += size
	}
	return dst
}
