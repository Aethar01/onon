package viewer

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"onon/internal/mupdf"
)

const syncMatchContextLimit = 64

type matchContextEntry struct {
	text      string
	highlight [2]int
	ready     bool
}

type matchContextCache struct {
	generation int
	query      string
	entries    []matchContextEntry
}

type matchContextResult struct {
	index     int
	text      string
	highlight [2]int
}

type matchContextLoader struct {
	view    *uiView
	stop    chan struct{}
	updates chan []matchContextResult
}

func (a *App) stopMatchContextLoader() {
	if a.search.matchLoader == nil {
		return
	}
	close(a.search.matchLoader.stop)
	a.search.matchLoader = nil
}

func (a *App) pollMatchContextUpdates() {
	loader := a.search.matchLoader
	if loader == nil {
		return
	}
	changed := false
	for {
		select {
		case batch, ok := <-loader.updates:
			if !ok {
				a.search.matchLoader = nil
				if changed {
					a.pendingRedraw = true
				}
				return
			}
			for _, res := range batch {
				if res.index >= 0 && res.index < len(loader.view.rows) {
					loader.view.rows[res.index].text = res.text
					loader.view.rows[res.index].highlight = res.highlight
				}
				if res.index >= 0 && res.index < len(a.search.contextCache.entries) {
					a.search.contextCache.entries[res.index] = matchContextEntry{
						text:      res.text,
						highlight: res.highlight,
						ready:     true,
					}
				}
				changed = true
			}
		default:
			if changed {
				loader.view.filtered = uiRowFilter{}
				a.pendingRedraw = true
			}
			return
		}
	}
}

// showSearchMatches lists every match of the current search with the line
// it is on; choosing one makes it the current match.
func (a *App) showSearchMatches() {
	if len(a.search.order) == 0 {
		a.message = a.searchStatusMessage()
		if a.search.query == "" {
			a.message = "no active search"
		}
		return
	}
	a.stopMatchContextLoader()
	pattern := parseSearchQuery(a.search.query, a.page)
	re, _ := compileSearchPattern(pattern) // it compiled for the search
	n := len(a.search.order)
	if a.search.contextCache.generation != a.search.generation || a.search.contextCache.query != a.search.query || len(a.search.contextCache.entries) != n {
		a.search.contextCache = matchContextCache{
			generation: a.search.generation,
			query:      a.search.query,
			entries:    make([]matchContextEntry, n),
		}
	}
	rows := make([]uiRow, n)
	for i, ref := range a.search.order {
		rows[i] = uiRow{index: i, key: "p. " + a.pageLabel(ref.page), value: strconv.Itoa(i)}
		if entry := a.search.contextCache.entries[i]; entry.ready {
			rows[i].text = entry.text
			rows[i].highlight = entry.highlight
		}
	}

	// Group pending hits by page so multiple hits on the same line stay ordered.
	var pendingPages []int
	pageIndices := map[int][]int{}
	for i, ref := range a.search.order {
		if a.search.contextCache.entries[i].ready {
			continue
		}
		if _, ok := pageIndices[ref.page]; !ok {
			pendingPages = append(pendingPages, ref.page)
		}
		pageIndices[ref.page] = append(pageIndices[ref.page], i)
	}

	// Synchronously populate up to syncMatchContextLimit hits (starting at the
	// current match's page) so small searches and the visible window appear at once.
	curPage := -1
	if a.search.current >= 0 && a.search.current < n {
		curPage = a.search.order[a.search.current].page
	}
	if curPage >= 0 && len(pageIndices[curPage]) > 0 {
		// Move curPage to the front of pendingPages.
		for idx, p := range pendingPages {
			if p == curPage {
				copy(pendingPages[1:idx+1], pendingPages[:idx])
				pendingPages[0] = curPage
				break
			}
		}
	}
	syncCount := 0
	var asyncPages []int
	seen := map[searchLine]int{}
	for _, p := range pendingPages {
		indices := pageIndices[p]
		if syncCount == 0 || syncCount+len(indices) <= syncMatchContextLimit {
			for _, i := range indices {
				text, highlight := a.searchMatchContext(a.search.order[i], pattern, re, seen)
				rows[i].text = text
				rows[i].highlight = highlight
				a.search.contextCache.entries[i] = matchContextEntry{text: text, highlight: highlight, ready: true}
			}
			syncCount += len(indices)
		} else {
			asyncPages = append(asyncPages, p)
		}
	}

	current := a.search.current
	// A backward search still running puts the hits it finds before the
	// ones listed.
	listed := a.search.prepended
	at := func(a *App, i int) int { return i + a.search.prepended - listed }
	view := a.showRowList("matches", "Matches for", rows, 80, 40, func(view *uiView) {
		view.detail = "/" + a.search.query
		preview := a.previewDocument(view, func(a *App, row uiRow) { a.previewSearchMatch(view, at(a, row.index)) })
		view.onClose = func(a *App) {
			a.stopMatchContextLoader()
			preview.restore(a)
			a.search.current = at(a, current)
			a.message = a.searchStatusMessage()
		}
		view.onSelect = func(a *App, row uiRow) {
			a.stopMatchContextLoader()
			preview.restore(a)
			a.closeUIView(view, false)
			a.search.current = at(a, row.index)
			a.focusSearchCurrent()
			a.message = a.searchStatusMessage()
		}
		view.selected = max(0, a.search.current)
	})
	view.notifiedSelected = view.selected

	if len(asyncPages) > 0 && a.doc != nil {
		doc := a.doc
		type matchJob struct {
			index int
			page  int
			quads []mupdf.Quad
		}
		var jobs []matchJob
		for _, p := range asyncPages {
			for _, i := range pageIndices[p] {
				ref := a.search.order[i]
				jobs = append(jobs, matchJob{
					index: i,
					page:  ref.page,
					quads: a.search.matches[ref.page][ref.hit].Quads,
				})
			}
		}
		loader := &matchContextLoader{
			view:    view,
			stop:    make(chan struct{}),
			updates: make(chan []matchContextResult, 8),
		}
		a.search.matchLoader = loader
		wake := a.wakeLoop
		go func() {
			defer close(loader.updates)
			bgSeen := map[searchLine]int{}
			batch := make([]matchContextResult, 0, 32)
			flush := func() bool {
				if len(batch) == 0 {
					return true
				}
				select {
				case <-loader.stop:
					return false
				case loader.updates <- batch:
					wake()
					batch = make([]matchContextResult, 0, 32)
					return true
				}
			}
			for _, job := range jobs {
				select {
				case <-loader.stop:
					return
				default:
				}
				text, hl := extractMatchContext(doc, job.page, job.quads, pattern, re, bgSeen)
				batch = append(batch, matchContextResult{index: job.index, text: text, highlight: hl})
				if len(batch) >= 32 {
					if !flush() {
						return
					}
				}
			}
			flush()
		}()
	}
}

// previewSearchMatch makes match i the current one and shows it in the
// middle of the larger part of the document view leaves, above it or
// below it.
func (a *App) previewSearchMatch(view *uiView, i int) {
	a.search.current = i
	a.focusSearchCurrent() // which centres it in the viewport
	rect, _ := view.frameGeometry(a)
	_, viewportH := a.viewportSize()
	h := float64(viewportH)
	top := float64(rect.Y - a.documentRect().Y)
	bottom := top + float64(rect.H)
	middle := top / 2
	if h-bottom > top {
		middle = (bottom + h) / 2
	}
	a.scrollBy(0, h/2-middle)
	a.message = a.searchStatusMessage()
}

// matchLead is about how much of a line is kept before a match, in bytes,
// so that a match far along a long line still shows.
const matchLead = 32

// searchLine is a line of a page that matches are on.
type searchLine struct {
	page int
	quad mupdf.Quad // its first
}

// searchMatchContext returns the text of the line a match of pattern,
// or of re for one that needs a regular expression, is on, and where in
// it the match is. A match far along the line has the line start a little
// before it, from a word where there is one. seen counts the matches of
// each line passed, a page's matches being in reading order, so that the
// second on a line is the second in its text.
func (a *App) searchMatchContext(ref searchHitRef, pattern searchPattern, re *regexp.Regexp, seen map[searchLine]int) (string, [2]int) {
	return extractMatchContext(a.doc, ref.page, a.search.matches[ref.page][ref.hit].Quads, pattern, re, seen)
}

func extractMatchContext(doc *mupdf.Document, page int, quads []mupdf.Quad, pattern searchPattern, re *regexp.Regexp, seen map[searchLine]int) (string, [2]int) {
	if doc == nil || len(quads) == 0 {
		return "", [2]int{}
	}
	first, last := quads[0], quads[len(quads)-1]
	sel, err := doc.ExtractSelection(page, first.UL, last.LR, mupdf.SelectLines)
	if err != nil {
		return "", [2]int{}
	}
	line := strings.Join(strings.Fields(sel.Text), " ")
	found := lineMatches(line, pattern, re)
	if len(found) == 0 {
		return line, [2]int{}
	}
	nth := 0
	if len(sel.Quads) > 0 {
		key := searchLine{page, sel.Quads[0]}
		nth = seen[key]
		seen[key]++
	}
	at := found[min(nth, len(found)-1)]
	if at[0] > matchLead {
		cut := at[0] - matchLead/2
		from := strings.LastIndexByte(line[:cut], ' ') + 1
		if from == 0 { // no word to start from, as in a long URL
			from = cut
			for !utf8.RuneStart(line[from]) {
				from++
			}
		}
		line = "…" + line[from:]
		shift := len("…") - from
		at = [2]int{at[0] + shift, at[1] + shift}
	}
	return line, at
}

// lineMatches finds where pattern, or re, matches in line, as the search
// found them on the page: a regular expression as it matches the text
// layer, and plain text ignoring case and runs of spaces, as MuPDF does.
func lineMatches(line string, pattern searchPattern, re *regexp.Regexp) [][2]int {
	var found [][2]int
	if re != nil {
		for _, loc := range re.FindAllStringSubmatchIndex(line, -1) {
			if loc[0] != loc[1] && wordBoundsHold(re, line, loc) {
				found = append(found, [2]int{loc[0], loc[1]})
			}
		}
		return found
	}
	needle := strings.ToLower(strings.Join(strings.Fields(pattern.text), " "))
	lower := strings.ToLower(line)
	if needle == "" || len(lower) != len(line) { // offsets in lower are line's
		return nil
	}
	for from := 0; ; {
		i := strings.Index(lower[from:], needle)
		if i < 0 {
			return found
		}
		found = append(found, [2]int{from + i, from + i + len(needle)})
		from += i + len(needle)
	}
}
